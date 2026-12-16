const modeler = new BpmnJS({ container: '#canvas' });
const byId = id => document.getElementById(id);
const fit = () => modeler.get('canvas').zoom('fit-viewport', 'auto');
let revision = 0;
let dirty = false;

async function preview() {
  const version = ++revision;
  byId('steps').replaceChildren();
  byId('status').textContent = 'Checking…';
  try {
    const { xml } = await modeler.saveXML();
    const response = await fetch('/api/v1/preview', { method: 'POST', body: xml });
    const plan = await response.json();
    if (version !== revision) return;
    if (!response.ok) throw new Error(plan.error);
    byId('status').textContent = plan.Process + ' · ' + plan.Steps.length + ' steps';
    for (const step of plan.Steps) {
      const item = document.createElement('li');
      item.textContent = step.Name || step.ID;
      const detail = document.createElement('small');
      detail.textContent = [step.Kind, step.Worker, step.Retries && step.Retries + ' retries']
        .filter(Boolean).join(' · ');
      item.append(detail);
      byId('steps').append(item);
    }
  } catch (error) {
    if (version === revision) byId('status').textContent = 'Preview unavailable — ' + error.message;
  }
}

async function loadDiagram(xml, name) {
  const { warnings } = await modeler.importXML(xml);
  byId('warning').textContent = warnings.map(w => w.message).join(' ');
  byId('name').textContent = name;
  dirty = false;
  fit();
  await preview();
}

function showError(error) {
  byId('warning').textContent = error.message;
}

modeler.on('commandStack.changed', () => {
  dirty = true;
  preview();
});
byId('fit').onclick = fit;
byId('open').onclick = () => byId('file').click();
byId('file').onchange = async event => {
  const file = event.target.files[0];
  event.target.value = '';
  if (!file || (dirty && !confirm('Replace the current diagram without exporting?'))) return;
  try {
    await loadDiagram(await file.text(), file.name);
  } catch (error) {
    showError(error);
  }
};
byId('export').onclick = async () => {
  try {
    const { xml } = await modeler.saveXML({ format: true });
    const link = document.createElement('a');
    link.href = URL.createObjectURL(new Blob([xml], { type: 'application/xml' }));
    link.download = byId('name').textContent.replace(/\.(bpmn|xml)$/i, '') + '.bpmn';
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    dirty = false;
  } catch (error) {
    showError(error);
  }
};
fetch('/example.bpmn').then(response => response.text())
  .then(xml => loadDiagram(xml, 'payment.bpmn')).catch(showError);
