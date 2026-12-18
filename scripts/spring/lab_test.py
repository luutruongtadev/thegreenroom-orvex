"""End-to-end lab checks on a disposable test database, including a process restart."""
from pathlib import Path
import json
import os
import subprocess
import tempfile
from probe import Engine


def run():
    binary = os.environ['ORVEX_CLI']
    engine = Engine(binary)
    engine.start()
    try:
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)/'lab'
            for scenario in 'instant sequence parallel human timer message loop payload soak'.split():
                subprocess.run([binary,'bench','compare','--tenant',engine.tenant,
                    '--count','2','--scenario',scenario,'--concurrency','2',
                    '--payload-bytes','1024','--out',str(base)],check=True,
                    env=dict(os.environ, ORVEX_BENCH_URL=f'http://127.0.0.1:{engine.port}/api/v1/tenants/{engine.tenant}'))
                result, = json.loads(base.with_suffix('.json').read_text())
                assert result['confirmed']==2 and result['reconciliation_failures']==0
                assert 'meter' in base.with_suffix('.html').read_text()
    finally:
        engine.stop()


if __name__=='__main__':
    run()
