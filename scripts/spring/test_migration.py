from pathlib import Path
from tempfile import TemporaryDirectory
from migrate import batch

example = Path(__file__).resolve().parents[2]/'examples/verify/camunda7'
with TemporaryDirectory() as root:
    folder = Path(root)/'source'
    folder.mkdir()
    for name in ['order', 'blocked']:
        (folder/f'{name}.bpmn').write_bytes((example/'order.bpmn').read_bytes())
    (folder/'order.suite.json').write_bytes(Path(__file__).with_name('order.suite.json').read_bytes())
    (folder/'invalid.bpmn').write_text('<broken>')
    output = Path(root)/'review'
    rows = batch(folder, output)
    assert rows['order.bpmn']['status'] == 'candidate-tested', rows
    assert len(rows['order.bpmn']['changes']) == 1
    assert rows['blocked.bpmn']['status'] == 'blocked'
    assert rows['invalid.bpmn']['status'] == 'invalid-input'
    assert (folder/'order.bpmn').read_bytes() == (example/'order.bpmn').read_bytes()
