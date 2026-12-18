"""Isolated test environments only. Embedded into orvex bench compare."""
import argparse
import concurrent.futures
import html
import http.client
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import time
import urllib.parse
import uuid

SCENARIOS = ['instant', 'sequence', 'parallel', 'human', 'timer', 'message', 'loop', 'payload', 'restart', 'soak']
ENGINES = ['orvex', 'camunda7', 'zeebe', 'flowable']


def model(s, name):
    steps = {'Done': {'type': 'end'}}
    start = 'Done'
    types = {'payload': 'string'}
    if s == 'sequence':
        for i in reversed(range(10)):
            key = f'Job{i}'
            steps[key] = dict(type='job', worker=name, next=start)
            start = key
    if s == 'parallel':
        start = 'Split'
        branches = ['Branch'+str(i) for i in range(5)]
        steps[start] = dict(type='parallel', next=branches)
        for b in branches:
            steps[b] = dict(type='choice', next='Join')
        steps['Join'] = dict(type='parallel', next='Done')
    if s in ('timer', 'human', 'message', 'loop', 'restart'):
        start = 'Wait'
        steps[start] = dict(type='human', next='Done')
        if s == 'timer':
            steps[start] = dict(type='timer', seconds=86400, next='Done')
        if s == 'message':
            steps[start] = dict(type='message', message=name, correlation='= payload', next='Done')
        if s == 'loop':
            types['ok'] = 'bool'
            steps[start].update(form={'ok': 'bool'}, next='Decide')
            steps['Decide'] = dict(type='choice', routes=[dict(when='ok', next='Done'), dict(next='Wait')])
    return dict(apiVersion='orvex/v1', kind='Workflow', metadata=dict(id=name),
                spec=dict(start=start, variables=types, steps=steps))


class Target:
    def __init__(self, name, args):
        self.name, self.args = name, args
        self.prefix = name.upper() + '_BENCH_'
        default = 'http://127.0.0.1:8788/api/v1/tenants/'+args.tenant if name == 'orvex' else ''
        self.url = urllib.parse.urlsplit(os.getenv(self.prefix+'URL', default))
        if self.url.scheme not in ('http','https') or not self.url.hostname or self.url.username or self.url.query:
            raise ValueError('Configure '+self.prefix+'URL with the test API base URL')
        self.headers = {'Content-Type':'application/json'}
        token = os.getenv(self.prefix+'AUTH')
        if token:
            self.headers['Authorization'] = token
        self.local = threading.local()
        self.process = 'Bench'+uuid.uuid4().hex[:14]
        s = args.scenario
        if name == 'orvex':
            source = json.dumps(model(s, self.process))
            self.deployment = self.call('/definitions', dict(Format='.json', Source=source))
        elif s not in ('instant', 'parallel', 'payload', 'soak'):
            raise ValueError('No comparable external adapter for '+s)
        else:
            self.process = os.environ[self.prefix+'PROCESS']
            if not re.fullmatch('[a-zA-Z0-9_-]+', self.process):
                raise ValueError('Invalid process ID')

    def call(self, path, body=None):
        if not hasattr(self.local, 'conn'):
            cls = http.client.HTTPSConnection if self.url.scheme == 'https' else http.client.HTTPConnection
            self.local.conn = cls(self.url.hostname, self.url.port, timeout=30)
        conn = self.local.conn
        try:
            conn.request('GET' if body is None else 'POST', self.url.path.rstrip('/')+path,
                         None if body is None else json.dumps(body), self.headers)
            response = conn.getresponse()
            data = response.read()
            if response.status not in (200, 201):
                raise RuntimeError(f'HTTP {response.status} on {path}')
            return json.loads(data)
        except Exception:
            conn.close()
            raise

    def execute(self):
        key = uuid.uuid4().hex
        s = self.args.scenario
        value = key if s == 'message' else 'x'*self.args.payload_bytes
        variables = dict(payload=value)
        if self.name == 'zeebe':
            row = self.call('/process-instances', dict(processDefinitionId=self.process,
                variables=variables, awaitCompletion=True, requestTimeout=25000))
            return str(row['processInstanceKey'])
        if self.name in ('flowable','camunda7'):
            flowable = self.name == 'flowable'
            if flowable:
                row = self.call('/runtime/process-instances', dict(processDefinitionKey=self.process,
                    businessKey=key, variables=[dict(name='payload',value=value,type='string')]))
            else:
                row = self.call('/process-definition/key/'+self.process+'/start',
                                dict(businessKey=key,variables=dict(payload=dict(value=value,type='String'))))
            if row.get('ended') is not True:
                raise RuntimeError('No synchronous completion evidence')
            return row['id']
        request = dict(self.deployment, BusinessKey=key, Variables=variables, IdempotencyKey=key)
        ident = self.call('/commands/start', request)['id']
        route = '/instances/'+ident
        row = self.call(route)
        if s == 'sequence':
            deadline = time.monotonic()+60
            while row['Status'] != 'completed':
                if time.monotonic() > deadline or row['Status'] != 'job':
                    raise RuntimeError('Sequence stalled')
                jobs = self.call('/jobs/activate', dict(Worker=self.process, MaxJobs=1))
                for job in jobs:
                    self.call('/instances/'+job['ID']+'/complete',
                              {k:job[k] for k in ('Step','Revision','Lease')})
                row = self.call(route)
            if sum(x.startswith('Job') for x in row['Path']) != 10:
                raise RuntimeError('Incomplete sequence')
        elif s == 'message':
            row = self.call('/messages', dict(Name=self.process, CorrelationKey=key, MessageID=key))
            if row['ID'] != ident:
                raise RuntimeError('Wrong correlation')
        elif s == 'loop':
            for i in range(100):
                row = self.call(route+'/complete', dict(Step='Wait', Revision=row['Revision'], Output={'ok':i==99}))
        elif s == 'parallel':
            if sum(x.startswith('Branch') for x in row['Path']) != 5:
                raise RuntimeError('Missing branch')
        expected = 'human' if s == 'restart' else s if s in ('human','timer') else 'completed'
        if row['Status'] != expected:
            raise RuntimeError('Expected '+expected)
        return ident


def resources(target):
    result = {}
    pid = os.getenv(target.prefix+'PID')
    if pid:
        proc = Path('/proc')/str(int(pid))
        stat = (proc/'stat').read_text().rsplit(')',1)[1].split()
        result['cpu_seconds'] = sum(map(int,stat[11:13]))/os.sysconf('SC_CLK_TCK')
        for name in ['status','io']:
            try:
                lines = (proc/name).read_text().splitlines()
            except PermissionError:
                continue
            for line in lines:
                k, v = line.split(':',1)
                if k in ('VmHWM','read_bytes','write_bytes'):
                    result[k]=int(v.split()[0])
    if os.getenv(target.prefix+'DB'):
        result['db_transactions']=int(subprocess.check_output([sys.argv[1], 'bench', 'pgstats'],
            env=dict(os.environ, ORVEX_BENCH_DB=os.environ[target.prefix+'DB'])))
    return result


def run(target, args):
    times, errors, ids = [], {}, set()
    lock = threading.Lock()
    before = resources(target)
    start = time.monotonic()
    count = 0
    duplicates = 0

    def lane():
        nonlocal count, duplicates
        while True:
            with lock:
                if count >= args.count or args.duration and time.monotonic()-start >= args.duration:
                    return
                count += 1
            t = time.monotonic()
            try:
                ident = target.execute()
                if not ident or ident == 'None':
                    raise RuntimeError('Empty ID')
                with lock:
                    if ident in ids:
                        duplicates += 1
                    else:
                        ids.add(ident)
                        times.append(time.monotonic()-t)
            except Exception as exc:
                msg = str(exc)[:100] if isinstance(exc,RuntimeError) else type(exc).__name__
                with lock:
                    errors[msg] = errors.get(msg,0)+1

    with concurrent.futures.ThreadPoolExecutor(args.concurrency) as pool:
        list(pool.map(lambda _: lane(), range(args.concurrency)))
    elapsed = time.monotonic()-start
    after = resources(target)
    if args.scenario == 'restart':
        # Close the deployment connection before the engine PID disappears.
        target.local.conn.close()
        subprocess.run([args.restart_hook],check=True,timeout=120)
    missing = 0
    if target.name == 'orvex':
        for ident in ids:
            try:
                row = target.call('/instances/'+ident)
                expected = dict(human='human',timer='timer',restart='human').get(args.scenario,'completed')
                if row['Status'] != expected:
                    missing += 1
            except Exception:
                missing += 1
    times.sort()
    rate = len(times)/elapsed
    price = os.getenv(target.prefix+'HOURLY_COST')
    return dict(engine=target.name, scenario=args.scenario, attempts=count, confirmed=len(times),
                seconds=elapsed, throughput=rate, errors=errors, duplicate_ids=duplicates,
                reconciliation_failures=missing if target.name=='orvex' else None,
                cost_per_million=float(price)*1e6/(3600*rate) if price and rate else None,
                resources={k:v if k=='VmHWM' else v-before[k] for k,v in after.items()},
                latency_ms={f'p{q}':round(times[math.ceil(len(times)*q/100)-1]*1000,3)
                            for q in (50,95,99)} if times else {})


def report(rows):
    maximum = max([r.get('throughput',0) for r in rows]+[1])
    result = ['<!doctype html><meta charset="utf-8"><title>Orvex Lab</title><style>body{font:16px system-ui;margin:4% auto;max-width:930px;color:#143451}meter{width:65%;height:28px}pre{background:#f3f7fa;padding:1rem;white-space:pre-wrap}</style><h1>Orvex Performance Lab</h1><p>Confirmed workflows/s · human, timer and restart measure admission. Compare only equivalent deployments and transports.</p>']
    for row in rows:
        rate = row.get('throughput',0)
        result.append(f'<h2>{html.escape(row["engine"])}</h2><meter max="{maximum}" value="{rate}"></meter> {rate:.2f}<pre>'+html.escape(json.dumps(row,indent=2))+'</pre>')
    return ''.join(result)


def duration(value):
    match = re.fullmatch(r'(\d+)([smh]?)',value)
    if not match:
        raise ValueError('use seconds, m or h')
    return int(match[1])*dict(s=1,m=60,h=3600).get(match[2],1)


def main():
    parser = argparse.ArgumentParser(prog='orvex bench')
    parser.add_argument('command',choices=['compare'])
    parser.add_argument('--engines',default='orvex')
    parser.add_argument('--scenario',choices=SCENARIOS,default='instant')
    parser.add_argument('--tenant',default='bench')
    parser.add_argument('--count',type=int)
    parser.add_argument('--duration',type=duration)
    parser.add_argument('--restart-hook',type=str)
    parser.add_argument('--payload-bytes',type=int,default=0)
    parser.add_argument('--concurrency',type=int,default=1)
    parser.add_argument('--out',default='benchmark')
    args = parser.parse_args(sys.argv[2:])
    if args.count is None:
        args.count = 10**9 if args.duration else 10
    if (not 1<=args.concurrency<=1000 or not 1<=args.count<=10**9 or not 0<=args.payload_bytes<=1000000
        or not re.fullmatch('[a-zA-Z0-9_-]+',args.tenant) or args.duration==0):
        parser.error('invalid bounds')
    if args.scenario=='restart' and not args.restart_hook:
        parser.error('supply an executable --restart-hook that waits for readiness')
    rows=[]
    for name in args.engines.split(','):
        if name not in ENGINES:
            parser.error('unknown engine')
        try:
            rows.append(run(Target(name,args),args))
        except Exception as exc:
            rows.append(dict(engine=name,errors={'setup or execution: '+str(exc)[:160]:1}))
    for row in rows:
        row.update(concurrency=args.concurrency, payload_bytes=args.payload_bytes)
    Path(args.out+'.json').write_text(json.dumps(rows,indent=2))
    Path(args.out+'.html').write_text(report(rows))
    print(json.dumps(rows,indent=2))
    return int(any(r['errors'] or r.get('duplicate_ids') or r.get('reconciliation_failures') or not r.get('confirmed') for r in rows))


if __name__ == '__main__':
    sys.exit(main())
