// Same-origin SDK. The host supplies a fresh API token for each request.
export function client({tenant,token=()=>''}){
  if(!/^[a-zA-Z0-9_-]+$/.test(tenant)) throw Error('Invalid tenant')
  async function call(path,body){
    const jwt=await token()
    const headers={'Content-Type':'application/json'}
    if(jwt) headers.Authorization='Bearer '+jwt
    const res=await fetch('/api/v1/tenants/'+tenant+path,{
      method:body?'POST':'GET',headers,body:JSON.stringify(body),redirect:'error'
    })
    const data=await res.json()
    if(!res.ok) throw Error(data.error||res.statusText)
    return data
  }
  return {
    versions:process=>call('/definitions?process='+encodeURIComponent(process)),
    definition:v=>call('/definitions/'+Number(v)),
    deploy:d=>call('/definitions',d),
    start:(deployment,key,variables={})=>call('/instances',{...deployment,BusinessKey:key,Variables:variables}),
    tasks:()=>call('/tasks'),
    complete:(task,output={})=>call('/instances/'+encodeURIComponent(task.ID)+'/complete',{Revision:task.Revision,Output:output})
  }
}

const css=`
:host{display:block;font:14px/1.5 system-ui;color:#162d39;min-width:0}
*{box-sizing:border-box}section{border:1px solid #d7e1e2;border-radius:16px;background:white;padding:22px}
h2{margin:0 0 16px;letter-spacing:-.6px}p{color:#516772;overflow-wrap:anywhere}
button,input,textarea,select{font:inherit;border:1px solid #ccd8db;background:white;color:inherit;border-radius:7px;padding:8px;min-width:0;max-width:100%}
button{cursor:pointer;font-weight:600}button:hover{background:#ecf8f6}button:disabled{opacity:.5}
.primary{background:#08685e;color:white;border-color:#08685e}.primary:hover{background:#064c46}
.row{display:flex;align-items:center;flex-wrap:wrap;gap:6px;margin:8px 0}
.flow{background:#f3f7f8;border-radius:10px;padding:12px;margin:16px 0}
input{flex:1;width:115px}textarea{font:13px/1.6 monospace;width:100%;margin:6px 0}
small{color:#08685e;font-weight:bold}article{padding:12px 0;border-top:1px solid #d7e1e2;overflow-wrap:anywhere}
pre{white-space:pre-wrap;background:#f3f7f8;padding:10px}output{display:block;margin-top:12px;color:#08685e;overflow-wrap:anywhere}
output.error{color:#a72b21}summary{cursor:pointer;margin:10px 0}
`
function panel(target,title,html){
  const root=target.shadowRoot||target.attachShadow({mode:'open'})
  root.innerHTML='<style>'+css+'</style><section><h2>'+title+'</h2>'+html+'<output role="status"></output></section>'
  const get=s=>root.querySelector(s)
  const action=fn=>async event=>{
    const button=event?.currentTarget
    if(button) button.disabled=true
    const out=get('output')
    out.className=''
    out.textContent='Working…'
    try{out.textContent=await fn()||''}
    catch(err){out.className='error';out.textContent=err.message}
    finally{if(button) button.disabled=false}
  }
  return {get,action}
}

export function designer(target,options){
  const api=client(options)
  const {get,action}=panel(target,'Workflow designer',`
    <div class="row"><input aria-label="Process" value="Order" id="process"><button id="versions">Versions</button></div>
    <div class="row" id="list"></div>
    <div class="flow"><small>START</small><div id="steps"></div><small>END</small>
    <div class="row"><button id="add">+ Step</button><button id="generate">Generate JSON</button></div></div>
    <details><summary>Deployment source &amp; variable types</summary>
    <select aria-label="Format"><option>.json</option><option>.yaml</option><option>.bpmn</option></select>
    <textarea id="source" aria-label="Source" rows="11"></textarea>
    <textarea id="types" aria-label="Variable types" rows="2">{}</textarea></details>
    <button id="deploy" class="primary">Deploy new version</button>`)
  const steps=get('#steps')
  function add(id){
    const row=document.createElement('div')
    row.className='row'
    row.innerHTML=`<select aria-label="Type"><option value="human">Approval</option><option value="job">Worker</option><option value="timer">Timer</option></select>
      <input aria-label="Step ID" placeholder="Step ID"><input aria-label="Setting" hidden>
      <button title="Move up">↑</button><button title="Remove">×</button>`
    const [kind,key,setting,up,remove]=row.children
    key.value=id
    kind.onchange=()=>{
      setting.hidden=kind.value==='human'
      setting.placeholder=kind.value==='job'?'Worker name':'Seconds'
      setting.value=''
    }
    up.onclick=()=>{if(row.previousElementSibling)steps.insertBefore(row,row.previousElementSibling)}
    remove.onclick=()=>row.remove()
    steps.append(row)
  }
  function generate(){
    const rows=[...steps.children]
    if(!rows.length) throw Error('Add at least one step')
    const ids=rows.map(row=>row.children[1].value.trim())
    const nodes=Object.create(null)
    rows.forEach((row,i)=>{
      const [kind,,setting]=row.children
      const id=ids[i]
      if(!id||id==='Done'||nodes[id])throw Error('Use unique step IDs. Done is reserved.')
      const step={type:kind.value,next:ids[i+1]||'Done'}
      if(step.type==='job')step.worker=setting.value.trim()
      if(step.type==='timer')step.seconds=Number(setting.value)
      nodes[id]=step
    })
    nodes.Done={type:'end'}
    get('details select').value='.json'
    get('#source').value=JSON.stringify({apiVersion:'orvex/v1',kind:'Workflow',metadata:{id:get('#process').value},spec:{start:ids[0],steps:nodes}},null,2)
  }
  add('Manager')
  get('#add').onclick=()=>add('')
  get('#generate').onclick=action(()=>{generate();get('details').open=true;return 'Generated from steps.'})
  get('#versions').onclick=action(async()=>{
    const list=get('#list')
    list.replaceChildren()
    for(const dep of await api.versions(get('#process').value)){
      const b=document.createElement('button')
      b.textContent='Load v'+dep.Version
      b.onclick=action(async()=>{
        const d=await api.definition(dep.Version)
        if(!['.json','.yaml','.bpmn'].includes(d.Format)) throw Error('Unsupported editor format '+d.Format)
        get('details select').value=d.Format
        get('#source').value=d.Source
        get('#types').value=JSON.stringify(d.Types||{})
        get('details').open=true
        return 'Loaded source v'+dep.Version+'. Deploy to publish a copy.'
      })
      list.append(b)
    }
    return list.children.length+' versions'
  })
  get('#deploy').onclick=action(async()=>{
    if(!get('#source').value)generate()
    const dep=await api.deploy({Format:get('details select').value,Source:get('#source').value,Types:JSON.parse(get('#types').value)})
    options.onDeploy?.(dep)
    return 'Deployed '+dep.Process+' v'+dep.Version
  })
  // Visual edits invalidate generated source so an older draft cannot be published silently.
  const invalidate=()=>{get('#source').value='';get('details select').value='.json'}
  steps.oninput=invalidate
  steps.addEventListener('click',e=>{if(e.target.tagName==='BUTTON')invalidate()},true)
  get('#add').addEventListener('click',invalidate)
  get('#process').oninput=invalidate
}

export function inbox(target,options){
  const api=client(options)
  const {get,action}=panel(target,'Approval inbox','<button>Refresh tasks</button><p></p><div></div>')
  const refresh=action(async()=>{
    const tasks=await api.tasks()
    const list=get('div')
    list.replaceChildren()
    for(const task of tasks){
      const card=document.createElement('article')
      card.innerHTML='<small></small><h3></h3><pre></pre><details><summary>Output variables</summary><textarea aria-label="Output">{}</textarea></details><button class="primary">Complete task</button>'
      card.querySelector('small').textContent=task.Process+' v'+task.Version+' / '+task.Step
      card.querySelector('h3').textContent=task.BusinessKey
      card.querySelector('pre').textContent=JSON.stringify(task.Variables,null,2)
      card.querySelector('button').onclick=action(async()=>{
        const result=await api.complete(task,JSON.parse(card.querySelector('textarea').value))
        card.remove()
        options.onComplete?.(result)
        return task.BusinessKey+' · '+result.Status
      })
      list.append(card)
    }
    return tasks.length?'':'No pending approvals'
  })
  get('button').onclick=refresh
  refresh()
  return refresh
}
