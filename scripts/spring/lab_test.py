"""End-to-end lab checks on a disposable test database, including a process restart."""
from pathlib import Path
import json
import os
import subprocess
import tempfile
import time
from probe import Engine


def run():
    binary = os.environ['ORVEX_CLI']
    engine = Engine(binary)
    engine.start()
    try:
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)/'lab'
            hook = Path(tmp)/'restart'
            hook.write_text("""#!/bin/sh
cd "$(dirname "$0")" || exit 1
touch requested
until test -f ready; do sleep 0.1; done
""")
            hook.chmod(0o700)
            for scenario in 'instant sequence parallel human timer message loop payload soak restart'.split():
                cmd = [binary, 'bench', 'compare', '--tenant', engine.tenant,
                       '--count', '2', '--scenario', scenario, '--concurrency', '2',
                       '--payload-bytes', '1024', '--out', str(base)]
                env = dict(os.environ, ORVEX_BENCH_URL=f'http://127.0.0.1:{engine.port}/api/v1/tenants/{engine.tenant}')
                if scenario == 'restart':
                    with subprocess.Popen(cmd + ['--restart-hook', str(hook)], env=env) as child:
                        try:
                            deadline = time.monotonic() + 30
                            while not (Path(tmp)/'requested').exists():
                                if child.poll() is not None or time.monotonic() > deadline:
                                    raise RuntimeError('Restart hook did not run')
                                time.sleep(.1)
                            engine.stop()
                            engine.start(port=engine.port)
                        finally:
                            (Path(tmp)/'ready').touch()
                        assert child.wait(timeout=45) == 0
                else:
                    subprocess.run(cmd, check=True, env=env)
                result, = json.loads(base.with_suffix('.json').read_text())
                assert result['confirmed']==2 and result['reconciliation_failures']==0
                assert 'meter' in base.with_suffix('.html').read_text()
    finally:
        engine.stop()


if __name__=='__main__':
    run()
