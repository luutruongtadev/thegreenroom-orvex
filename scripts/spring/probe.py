"""Small completion probe and crash drill. Use a disposable PostgreSQL DB."""
import argparse
import http.client
import json
import math
import os
from pathlib import Path
import socket
import subprocess
import time
import uuid

HERE = Path(__file__).resolve().parent


class Engine:
    def __init__(self, binary):
        self.binary = binary
        self.tenant = 'drill-' + uuid.uuid4().hex

    def start(self, port=None):
        if port is None:
            with socket.socket() as sock:
                sock.bind(('127.0.0.1', 0))
                port = sock.getsockname()[1]
        self.port = port
        self.process = subprocess.Popen([self.binary, 'engine'], env={
            'DATABASE_URL': os.environ['DATABASE_URL'], 'GIN_MODE': 'release',
            'ORVEX_ADDR': f'127.0.0.1:{self.port}', 'ORVEX_NO_DEMO': '1',
            'ORVEX_GRPC_ADDR': 'off', 'ORVEX_DEV': '1', 'ORVEX_DEV_TENANT': self.tenant})
        self.conn = http.client.HTTPConnection('127.0.0.1', self.port, timeout=10)
        for _ in range(150):
            if self.process.poll() is not None:
                break
            try:
                self.call('definitions')
                return
            except ConnectionRefusedError:
                self.conn.close()
                time.sleep(.1)
        self.stop()
        raise RuntimeError('Engine not ready')

    def stop(self):
        self.conn.close()
        self.process.kill()
        self.process.wait(timeout=10)

    def call(self, route, data=None):
        self.conn.request('GET' if data is None else 'POST',
                          f'/api/v1/tenants/{self.tenant}/' + route,
                          None if data is None else json.dumps(data),
                          {'Content-Type': 'application/json'})
        response = self.conn.getresponse()
        result = json.load(response)
        if response.status not in (200, 202):
            raise RuntimeError(response.status, result)
        return result


def drill(engine):
    order = HERE.parents[1] / 'sdk/spring-boot/consumer/src/test/resources/order.bpmn'
    deployment = engine.call('definitions', {'Format': '.bpmn', 'Source': order.read_text()})
    request = dict(deployment, BusinessKey='sale', IdempotencyKey='sale')
    instance = engine.call('commands/start', request)
    claim = {'Worker': 'charge', 'LeaseSeconds': 5}
    job, = engine.call('jobs/activate', claim)
    engine.stop()
    engine.start()
    assert engine.call('commands/start', request) == instance
    for _ in range(100):
        jobs = engine.call('jobs/activate', claim)
        if jobs:
            break
        time.sleep(.15)
    retry, = jobs
    assert retry['Lease'] != job['Lease'] and retry['IdempotencyKey'] == job['IdempotencyKey']
    route = 'instances/' + instance['id'] + '/complete'
    def complete(row):
        return engine.call(route, {key: row[key] for key in ('Step', 'Lease', 'Revision')})
    try:
        complete(job)
    except RuntimeError as exc:
        assert exc.args[0] == 409
    else:
        raise AssertionError('stale lease accepted')
    assert complete(retry)['Status'] == 'completed'
    engine.stop()
    engine.start()
    assert engine.call('commands/start', request) == instance
    assert engine.call('instances/' + instance['id'])['Status'] == 'completed'
    assert not engine.call('jobs/activate', claim)
    return 'passed'


def stats(ns):
    samples = sorted(ns)
    def percentile(p):
        return round(samples[math.ceil(p * len(ns)) - 1] / 1e6, 3)
    return dict(p50_ms=percentile(.50), p95_ms=percentile(.95), p99_ms=percentile(.99),
                sequential_per_sec=round(len(ns)*1e9/sum(ns), 2), samples_ns=ns)


def cpu_ns(pid):
    stat = Path(f'/proc/{pid}/stat').read_text().rsplit(')', 1)[1].split()
    return int(sum(map(int, stat[11:13])) * 1e9 / os.sysconf('SC_CLK_TCK'))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('binary')
    parser.add_argument('--flowable', type=Path, help='optional Flowable 7.2 classpath file')
    parser.add_argument('--classpath', nargs=2, type=Path, metavar=('C7', 'C8'))
    parser.add_argument('--samples', type=int, default=30, choices=range(1, 201))
    args = parser.parse_args()
    if args.flowable and not args.classpath:
        parser.error('--flowable requires --classpath')
    engine = Engine(args.binary)
    engine.start()
    try:
        result = {'restart': drill(engine)}
        if args.classpath:
            result.update(warmup=5, measured=args.samples, concurrency=1,
                          workload='Instant start to end, no task, mixed storage and transports; not a capacity ranking')
            deployment = engine.call('definitions', {'Format': '.bpmn', 'Source': (HERE/'instant.bpmn').read_text()})
            ns = []
            for i in range(args.samples+5):
                if i == 5:
                    cpu = cpu_ns(engine.process.pid)
                start = time.perf_counter_ns()
                row = engine.call('instances', dict(deployment, BusinessKey=str(i)))
                ns.append(time.perf_counter_ns()-start)
                assert row['Status'] == 'completed'
            used = cpu_ns(engine.process.pid) - cpu
            lines = Path(f'/proc/{engine.process.pid}/status').read_text().splitlines()
            peak = next(int(line.split()[1]) for line in lines if line.startswith('VmHWM:'))
            result['orvex_http_pg'] = dict(stats(ns[5:]), cpu_ns=used, peak_rss_kib=peak)
    finally:
        engine.stop()
    if args.classpath:
        profiles = [(7, args.classpath[0], 'camunda_7.24_h2'),
                    (8, args.classpath[1], 'zeebe_8.7_test_engine')]
        if args.flowable:
            profiles.append(('Flowable', args.flowable, 'flowable_7.2_h2'))
        for version, cp, profile in profiles:
            output = subprocess.check_output(['java', '-cp', cp.read_text().strip(),
                f'Probe{version}.java', str(args.samples+5)], cwd=HERE, text=True, timeout=120)
            ns = [int(line.split()[1]) for line in output.splitlines() if line.startswith('SAMPLE ')]
            assert len(ns) == args.samples+5
            counters = {line.split()[0]: int(line.split()[1]) for line in output.splitlines()
                        if line.startswith(('RSS ', 'CPU '))}
            result[profile] = dict(stats(ns[5:]), cpu_ns=counters['CPU'], peak_rss_kib=counters['RSS'])
    print(json.dumps(result, indent=2))


if __name__ == '__main__':
    main()
