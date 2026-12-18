"""Exclusive, disposable PostgreSQL container. Never uses a supplied DATABASE_URL."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
import secrets
import socket
import socketserver
import subprocess
import threading
import time
from probe import Engine, HERE, drill


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True, timeout=100).strip()


class Proxy(socketserver.ThreadingTCPServer):
    daemon_threads = True


class Link(socketserver.BaseRequestHandler):
    def handle(self):
        try:
            if self.server.down.is_set():
                return
            with socket.create_connection(self.server.dest, timeout=3) as db:
                import select
                while not self.server.down.is_set():
                    for src in select.select([self.request, db], [], [], .05)[0]:
                        data = src.recv(65536)
                        if not data:
                            return
                        (db if src is self.request else self.request).sendall(data)
        except OSError:
            return


def wait_ready(container):
    for _ in range(45):
        try:
            docker('exec',container,'pg_isready','-U','postgres','-h','127.0.0.1')
            return
        except subprocess.CalledProcessError:
            time.sleep(1)
    raise RuntimeError('Postgres startup failed')


def scenarios(binary, proxy, container, pending):
    one, two = Engine(binary), Engine(binary)
    two.tenant = one.tenant
    one.start()
    try:
        print('engine crash and lease recovery:', drill(one))
        two.start()
        try:
            xml = (HERE.parents[1]/'sdk/spring-boot/consumer/src/test/resources/order.bpmn').read_text()
            dep = one.call('definitions',dict(Format='.bpmn',Source=xml))
            req = dict(dep,BusinessKey='race',IdempotencyKey='race')
            with ThreadPoolExecutor(2) as pool:
                ids = list(pool.map(lambda e:e.call('commands/start',req)['id'], [one,two]))
                assert ids[0] == ids[1]
                claims = list(pool.map(lambda e:e.call('jobs/activate',{'Worker':'charge'}),[one,two]))
            job, = (claims[0] or []) + (claims[1] or [])
            route = 'instances/'+ids[0]
            # Commit, close the connection without consuming the reply, reconcile through replica two.
            body = json.dumps({k:job[k] for k in ('Step','Revision','Lease')})
            one.conn.request('POST','/api/v1/tenants/'+one.tenant+'/'+route+'/complete',body,{'Content-Type':'application/json'})
            for _ in range(50):
                if two.call(route)['Status']=='completed':
                    break
                time.sleep(.1)
            one.conn.close()
            two.conn.close()  # Long drills can exceed the engine HTTP keep-alive timeout.
            assert two.call(route)['Status']=='completed'
            msg = dict(MessageID='only-once',CorrelationKey='sale',Name='waiting',TimeToLive=120)
            assert one.call('messages',msg)['Buffered']
            try:
                two.call('messages',msg)
            except RuntimeError as ex:
                assert ex.args[0]==409
            else:
                raise AssertionError('duplicate accepted')
            print('two replicas, lost completion response, duplicate buffered message: passed')
            proxy.down.set()
            time.sleep(.25)
            try:
                one.call('commands/start',req)
            except (RuntimeError,OSError):
                pass
            else:
                raise AssertionError('partition ineffective')
            finally:
                proxy.down.clear()
                one.conn.close()
            assert one.call('commands/start',req)['id']==ids[0]
            print('network partition: passed')
            yaml = 'apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: Queue}\nspec:\n  start: Review\n  steps:\n    Review: {type: human, next: Done}\n    Done: {type: end}\n'
            dep=one.call('definitions',dict(Format='.yaml',Source=yaml))
            waiting=[one.call('instances',dict(dep,BusinessKey=str(n)))['ID'] for n in range(pending)]
            one.stop()
            docker('restart',container)
            wait_ready(container)
            proxy.dest=('127.0.0.1',int(docker('port',container,'5432/tcp').split(':')[-1]))
            one.start()
            for ident in waiting:
                assert one.call('instances/'+ident)['Status']=='human'
            two.conn.close()  # Long drills can exceed the engine HTTP keep-alive timeout.
            assert two.call(route)['Status']=='completed'
            print('PostgreSQL and application restart:',len(waiting),'waiting instances recovered')
        finally:
            two.stop()
    finally:
        one.stop()


if __name__ == '__main__':
    if not __debug__:
        raise RuntimeError('Assertions must be enabled')
    parser=argparse.ArgumentParser()
    parser.add_argument('binary')
    parser.add_argument('--pending',type=int,default=20)
    args=parser.parse_args()
    if not 1<=args.pending<=100000:
        parser.error('pending must be 1..100000')
    password=secrets.token_hex(16)
    db=docker('run','-d','-p','127.0.0.1::5432','-e','POSTGRES_PASSWORD='+password,'postgres:17-alpine')
    try:
        wait_ready(db)
        port=int(docker('port',db,'5432/tcp').split(':')[-1])
        with Proxy(('127.0.0.1',0),Link) as proxy:
            proxy.dest=('127.0.0.1',port)
            proxy.down=threading.Event()
            threading.Thread(target=proxy.serve_forever,daemon=True).start()
            os.environ['DATABASE_URL']=f'postgres://postgres:{password}@127.0.0.1:{proxy.server_address[1]}/postgres?sslmode=disable'
            scenarios(args.binary,proxy,db,args.pending)
            proxy.shutdown()
    finally:
        docker('rm','-fv',db)
