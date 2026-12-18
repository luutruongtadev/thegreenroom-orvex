"""Review a directory of Camunda 7 models. Never deploy or rewrite the originals."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
from xml.dom import minidom
from xml.parsers.expat import ExpatError

BPMN = 'http://www.omg.org/spec/BPMN/20100524/MODEL'
CMP = re.compile(r'\$\{\s*([A-Za-z_][A-Za-z_0-9]*)\s*(>=|<=|==|!=|>|<)\s*(-?(?:0|[1-9][0-9]*))\s*\}')


def cli(*args):
    return subprocess.run([os.getenv('ORVEX_CLI', 'orvex'), *args],
                          capture_output=True, text=True, timeout=60)


def convert(source, target):
    target.mkdir(parents=True)
    raw = source.read_bytes()
    if b'<!DOCTYPE' in raw.upper() or b'\0' in raw:
        raise ValueError('Use UTF-8 BPMN without a DTD')
    doc = minidom.parseString(raw)
    if not doc.getElementsByTagNameNS(BPMN, 'process'):
        raise ValueError('No BPMN process')
    suite = source.with_suffix('.suite.json')
    types = json.loads(suite.read_text()).get('types', {}) if suite.exists() else {}
    declared = ','.join(f'{key}={value}' for key, value in types.items())
    original = cli('analyze', '-types', declared, source)
    (target/'original.json').write_text(original.stdout or json.dumps({'error': original.stderr}))
    changes = []
    for node in doc.getElementsByTagNameNS(BPMN, 'conditionExpression'):
        if node.getAttribute('language').lower() not in ('', 'juel') or len(node.childNodes) != 1:
            continue
        child = node.firstChild
        if child.nodeType not in (child.TEXT_NODE, child.CDATA_SECTION_NODE):
            continue
        match = CMP.fullmatch(child.data.strip())
        if match and types.get(match[1]) == 'int' and abs(int(match[3])) < 2**63:
            changes.append({'flow': node.parentNode.getAttribute('id'), 'original': child.data})
            child.data = ' '.join(match.groups())
            node.setAttribute('language', 'cel')
    candidate = target/'candidate.bpmn'
    candidate.write_bytes(doc.toxml(encoding='utf-8') if changes else raw)
    result = cli('migrate', '-types', declared, candidate, target/'native')
    row = {'changes': changes, 'status': 'blocked', 'detail': result.stderr.strip()}
    if result.returncode:
        return row
    report = json.loads((target/'native/review.json').read_text())
    row['review'] = [n['ID'] for n in report['Nodes'] if n['Status'] != 'supported']
    if not suite.exists():
        row['status'] = 'needs-suite'
        return row
    check = cli('verify', '-junit', target/'verify.xml', candidate,
                target/'native/process.json', suite)
    (target/'verify.json').write_text(check.stdout or json.dumps({'error': check.stderr}))
    if check.returncode:
        row.update(status='failed', detail=check.stderr.strip())
    else:
        row['status'] = 'candidate-tested'
    return row


def batch(folder, output):
    files = sorted(folder.rglob('*.bpmn'))
    if not files or output.resolve().is_relative_to(folder.resolve()):
        raise ValueError('Supply a BPMN directory and a new destination outside it')
    output.mkdir(parents=True)
    rows = {}
    for file in files:
        relative = file.relative_to(folder)
        try:
            rows[str(relative)] = convert(file, output/relative)
        except (ValueError, ExpatError, OSError, subprocess.TimeoutExpired, AttributeError) as error:
            rows[str(relative)] = {'status': 'invalid-input', 'detail': str(error)}
    (output/'index.json').write_text(json.dumps(rows, indent=2))
    return rows


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('folder', type=Path)
    parser.add_argument('output', type=Path)
    options = parser.parse_args()
    result = batch(options.folder.resolve(), options.output.resolve())
    print(json.dumps(result, indent=2))
    raise SystemExit(int(any(r['status'] != 'candidate-tested' for r in result.values())))
