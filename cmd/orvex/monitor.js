// The diagram is a projection of the instance's pinned plan, never the latest deployment.
const labels={human:'Awaiting approval',job:'Waiting for worker',retry:'Retry scheduled',timer:'Waiting for timer',incident:'Incident',completed:'Completed',cancelled:'Cancelled'}
const kinds={startEvent:'Start',endEvent:'End',userTask:'Human task',serviceTask:'Service task',exclusiveGateway:'Decision',timer:'Timer',task:'Task'}
const closed=i=>['completed','cancelled'].includes(i.Status)
const name=n=>n.Name||(['startEvent','endEvent'].includes(n.Kind)?kinds[n.Kind]:n.ID)
const date=t=>t&&!t.startsWith('0001')?new Date(t).toLocaleString():'—'
function el(parent,tag,text,cls){
 const node=document.createElement(tag)
 if(cls)node.className=cls
 node.textContent=text
 parent.append(node)
 return node
}
function svg(parent,tag,attrs,text){
 const n=document.createElementNS('http://www.w3.org/2000/svg',tag)
 for(const [k,v] of Object.entries(attrs))n.setAttribute(k,v)
 if(text)n.textContent=text
 parent.append(n)
 return n
}

function diagram(container,{Nodes,Instance:i},select){
 const graph=container.querySelector('svg'), viewport=container.querySelector('.viewport')
 graph.replaceChildren()
 const byID=new Map(Nodes.map(n=>[n.ID,n]))
 const levels=[], visited=new Set(i.Path)
 for(const n of Nodes){
  n.level??=0
  ;(levels[n.level]??=[]).push(n)
  for(const id of n.Next||[]){
   const next=byID.get(id)
   next.level=Math.max(next.level||0,n.level+1)
  }
 }
 const height=Math.max(240,Math.max(...levels.map(l=>l.length))*135+40)
 let width=32
 for(const level of levels){
  const half=Math.max(...level.map(n=>n.Kind.endsWith('Event')?27:76))
  level.forEach((n,k)=>{
   n.x=width+half
   n.y=height/2+(k-(level.length-1)/2)*135
   n.r=n.Kind.endsWith('Event')?20:n.Kind==='exclusiveGateway'?30:76
  })
  width+=half*2+76
 }
 width-=44
 graph.setAttribute('viewBox','0 0 '+width+' '+height)
 const active=i.Status==='incident'?'#bd391e':'#225edc', green='#12806b', gray='#93a2b7'
 const path=new Map(i.Path.map((id,k)=>[id,i.Path[k+1]]))
 for(const n of Nodes)for(const id of n.Next||[]){
  const to=byID.get(id), x=n.x+n.r, end=to.x-to.r
  const color=path.get(n.ID)===id?green:gray
  // Route long edges through a separate lane above intervening nodes.
  let d='M'+x+' '+n.y
  if(to.level>n.level+1)d+=' H'+(x+24)+' V18 H'+(end-24)+' V'+to.y
  else if(n.y!==to.y)d+=' H'+((x+end)/2)+' V'+to.y
  svg(graph,'path',{d:d+' H'+end,fill:'none',stroke:color,'stroke-width':2,'stroke-linejoin':'round'})
  svg(graph,'path',{d:'M'+end+' '+to.y+' l-9 -5 v10 Z',fill:color})
 }
 for(const n of Nodes){
  const current=n.ID===i.Step&&!closed(i)
  const done=visited.has(n.ID)&&!(i.Status==='cancelled'&&i.Step===n.ID)
  const color=current?active:done?green:gray
  const g=svg(graph,'g',{transform:'translate('+n.x+' '+n.y+')',tabindex:0,role:'button','aria-label':name(n)+(current?', current token':''),class:'step'})
  g.onclick=()=>select(n,current,done)
  g.onkeydown=e=>{if(['Enter',' '].includes(e.key)){e.preventDefault();g.onclick()}}
  svg(g,'title',{},name(n)+' · '+n.ID)
  const attrs={stroke:color,'stroke-width':current?2.6:2,fill:current?(i.Status==='incident'?'#fff0eb':'#e9f1ff'):done?'#e9faf3':'white'}
  const text={fill:'#1e3049','text-anchor':'middle','font-size':14,'font-weight':550}
  if(n.Kind.endsWith('Event')){
   svg(g,'circle',{...attrs,r:19,'stroke-width':n.Kind==='endEvent'?4:2})
   if(done)svg(g,'path',{d:'M-8 0l5 5 10-11',fill:'none',stroke:green,'stroke-width':2.5})
   svg(g,'text',{...text,y:44},name(n).slice(0,16))
  }else if(n.Kind==='exclusiveGateway'){
   svg(g,'path',{...attrs,d:'M0 -30L30 0 0 30 -30 0Z'})
   svg(g,'path',{d:'M-8 -8L8 8M8 -8L-8 8',stroke:color,'stroke-width':3})
   svg(g,'text',{...text,y:51},name(n).slice(0,18))
  }else{
   svg(g,'rect',{...attrs,x:-76,y:-40,width:152,height:80,rx:9})
   const icon={userTask:'M-62 -22a4 4 0 1 0 8 0a4 4 0 1 0 -8 0 M-66 -11q1-7 8-7t8 7',timer:'M-66 -19a8 8 0 1 0 16 0a8 8 0 1 0 -16 0 M-58 -25v6l4 2',serviceTask:'M-66 -26h16v6h-16z M-66 -17h16v6h-16z'}
   svg(g,'path',{d:icon[n.Kind]||'M-65 -26h14v15h-14z M-62 -21h8 M-62 -17h8',stroke:color,'stroke-width':1.6,fill:'none'})
   svg(g,'text',{...text,y:9},name(n).length>18?name(n).slice(0,16)+'…':name(n))
   svg(g,'text',{...text,y:27,'font-size':11,fill:'#52647e','font-weight':400},kinds[n.Kind])
   if(done&&!current)svg(g,'text',{x:51,y:-17,fill:green},'✓')
  }
  if(current){
   const token=svg(g,'g',{class:'token',transform:'translate(0 -53)'})
   svg(token,'rect',{x:-39,y:-14,width:78,height:26,rx:13,fill:active})
   svg(token,'circle',{cx:-24,cy:-1,r:4,fill:'white'})
   svg(token,'text',{x:-13,y:3,fill:'white','font-weight':650,'font-size':12},'1 token')
  }
 }
 let zoom=1
 function scale(factor){
  zoom=factor?Math.min(2,Math.max(.45,zoom*factor)):Math.min(1.15,Math.max(.72,(viewport.clientWidth-24)/width))
  graph.style.width=width*zoom+'px'
  graph.style.height=height*zoom+'px'
  const focus=byID.get(i.Step)
  viewport.scrollLeft=focus.x*zoom-viewport.clientWidth/2
  viewport.scrollTop=focus.y*zoom-viewport.clientHeight/2
 }
 scale()
 container.querySelector('.minus').onclick=()=>scale(.8)
 container.querySelector('.plus').onclick=()=>scale(1.25)
 container.querySelector('.fit').onclick=()=>scale()
}

const style=`
:host{display:block;container-type:inline-size;color:#172944;font:14px/1.48 system-ui;--blue:#2059d5;--line:#dce3ed;--muted:#5c6d84}
*{box-sizing:border-box}button,select,input,textarea{font:inherit;color:inherit;border:1px solid #cfd8e4;background:white;border-radius:5px;padding:8px 12px;max-width:100%;min-width:0}
button{cursor:pointer;font-weight:550}button:hover{background:#eef4ff}button:disabled{opacity:.6;cursor:wait}
.grid{display:grid;grid-template-columns:minmax(266px,25%) minmax(0,1fr);gap:16px;padding-bottom:24px}
aside,main{border:1px solid var(--line);border-radius:8px;background:white;overflow:hidden;min-width:0}
main{align-self:start}aside{min-height:560px}
.row{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.toolbar,section,.head{padding:18px 20px}.toolbar{border-bottom:1px solid var(--line);padding:16px}
h2,h3,p{margin:0;overflow-wrap:anywhere}h2{font-size:20px;letter-spacing:-.45px}h3{font-size:15px}
small,.sub{font-size:12px;color:var(--muted);overflow-wrap:anywhere}
.grow{flex:1}.toolbar input,.toolbar select{width:100%;margin-top:10px;font-size:13px}
.items{max-height:65vh;overflow:auto}.item{display:block;text-align:left;border:none;box-shadow:inset 0 -1px var(--line);border-radius:0;width:100%;padding:16px;font-weight:400;overflow-wrap:anywhere}
.item.selected{background:#edf3ff;box-shadow:inset 4px 0 var(--blue),inset 0 -1px var(--line)}
.item strong{display:block;margin:5px 0;font-size:15px}.item.selected strong{color:#164ebf}
.item small{display:block}.pill{font-size:12px;font-weight:550;color:#194dae;background:#e8f0ff;border-radius:15px;padding:4px 10px}
.incident{color:#b23218;background:#ffefe9}.completed{color:#08715c;background:#dcf6ed}.cancelled{color:#555;background:#eee}
.head .sub{margin-top:5px}.map{border-block:1px solid var(--line);background:#f9fbfe}
.viewport{overflow:auto;display:grid;max-height:350px;min-height:238px;align-items:center;background:radial-gradient(#ccd7e7 .8px,transparent .9px) 0 0/16px 16px}
svg{margin:auto;display:block}.step{cursor:pointer}.step:hover{filter:brightness(.95)}
.legend{padding:10px 18px;color:var(--muted);font-size:12px;gap:14px;background:white;border-top:1px solid var(--line)}
.legend span:before{content:'';display:inline-block;width:9px;height:9px;border-radius:50%;margin-right:6px;background:var(--dot)}
.legend button,.reload{padding:4px 9px;font-size:13px}
.tabs{border-bottom:1px solid var(--line);padding:0 16px;gap:4px}.tabs button{border:none;border-radius:0;padding:13px 10px;color:var(--muted);font-size:13px}
.tabs .on{color:var(--blue);box-shadow:inset 0 -3px var(--blue)}
.data{min-height:125px}.pair{display:grid;grid-template-columns:30% 1fr;gap:10px;border-bottom:1px solid #edf0f5;padding:8px 0;font-size:13px;overflow-wrap:anywhere}
.pair span{color:var(--muted)}.pair b{font-weight:500;white-space:pre-wrap}
.blank{padding:32px 20px;color:var(--muted);text-align:center}
.primary{background:var(--blue);border-color:var(--blue);color:white}.primary:hover{background:#1444b5}
footer{padding:14px 20px;border-top:1px solid var(--line);background:#fafbfe}
textarea{width:100%;font-family:monospace}summary{cursor:pointer}output{display:block;color:#a13918;margin:0 0 8px}output:empty{display:none}
@container(max-width:760px){.grid{grid-template-columns:1fr;gap:10px}aside{min-height:0}.items{display:flex;max-height:160px}.item{flex:0 0 230px}.toolbar{padding:10px}.toolbar input,.toolbar select{max-width:48%;margin-right:2%}.legend{gap:7px;padding:8px}.tabs{padding:0 4px}.tabs button{padding:10px 6px}.head,section{padding:14px}.viewport{min-height:190px}}
`

export function mount(target,options){
 const {tenant,inbox,token=()=>''}=options
 const root=target.shadowRoot||target.attachShadow({mode:'open'})
 const $=s=>root.querySelector(s)
 root.innerHTML=`<style>${style}</style><output role="status"></output><div class="grid">
 <aside><div class="toolbar"><div class="row"><h3 class="grow"></h3><button class="reload">↻ Refresh</button></div>
 <input type="search" placeholder="Search process, key or step" aria-label="Search loaded instances"><select aria-label="Status"></select></div>
 <div class="items"></div></aside><main></main></div>`
 const main=$('main'),items=$('.items'), filter=$('select'), notice=$('output')
 const statuses={active:'Active instances',all:'All statuses',jobs:'Jobs & retries',...labels}
 for(const [value,text] of Object.entries(statuses))filter.add(new Option(text,value))
 filter.hidden=inbox
 filter.value=inbox?'human':Object.hasOwn(statuses,options.status)?options.status:'active'
 let rows=[],selected=options.id,epoch=0,serial=0,tab=inbox?'Task':'Overview',disposed=false
 const base='/api/v1/tenants/'+encodeURIComponent(tenant)
 async function call(path,body){
  const jwt=await token()
  const res=await fetch(base+path,{headers:{'Content-Type':'application/json',...(jwt?{Authorization:'Bearer '+jwt}:{})},method:body?'POST':'GET',body:JSON.stringify(body),redirect:'error'})
  const data=await res.json()
  if(!res.ok)throw Error(res.status===409?'This instance changed. Refresh before continuing.':data.error)
  return data
 }
 function error(err){if(!disposed){notice.style.color='';notice.textContent=err.message}}
 function pair(parent,label,value){
  const row=el(parent,'div','','pair')
  el(row,'span',label)
  el(row,'b',String(value??'—'))
 }
 function button(parent,label,action,cls){
  const b=el(parent,'button',label,cls)
  b.onclick=async()=>{b.disabled=true;try{await action()}catch(err){error(err)}finally{b.disabled=false}}
  return b
 }
 async function show(id,step){
  const key=++serial
  selected=id
  for(const item of items.children)item.classList.toggle('selected',item.dataset.id===id)
  main.replaceChildren()
  if(!id){el(main,'p',inbox?'No matching approvals.':'No matching instances.','blank');return}
  const path='/instances/'+encodeURIComponent(id)
  const graph=await call(path+'/diagram'+(inbox&&step?'?step='+encodeURIComponent(step):''))
  if(disposed||key!==serial)return
  if(inbox&&graph.Instance.Status!=='human')throw Error('This task has moved. Refresh the inbox.')
  const i=graph.Instance, here=graph.Nodes.find(n=>n.ID===i.Step)
  main.innerHTML=`<div class="head"><div class="row"><h2 class="grow"></h2></div><p class="sub"></p></div>
  <div class="map"><div class="viewport"><svg role="group" aria-label="Workflow diagram"></svg></div>
  <div class="legend row"><span style="--dot:#12806b">Visited</span><span style="--dot:#225edc">Current token</span><span style="--dot:#93a2b7">Not visited</span>
  <div class="grow"></div><button class="minus" aria-label="Zoom out">−</button><button class="fit">Center</button><button class="plus" aria-label="Zoom in">+</button></div></div>
  <div class="tabs row"></div><section class="data"></section>`
  if(closed(i))$('.legend span:nth-child(2)').remove()
  else if(i.Status==='incident')$('.legend span:nth-child(2)').style.setProperty('--dot','#bd391e')
  $('.head h2').textContent=i.BusinessKey
  el($('.head .row'),'span',labels[i.Status],'pill '+i.Status)
  $('.head .sub').textContent=i.Process+'   /   Version '+i.Version+'   ·   '+(closed(i)?'Last step: ':'Current step: ')+name(here)+'   ·   Revision '+i.Revision
  const pane=$('.data'),tabs=$('.tabs')
  const choices=inbox?['Task','Variables','Path']:['Overview','Variables','Path','History']
  const info=n=>{
   pair(pane,'Step ID',n.ID)
   pair(pane,'Type',kinds[n.Kind])
   if(n.Next?.length)pair(pane,'Outgoing',n.Next.join('  /  '))
  }
  async function draw(which){
   tab=which
   for(const b of tabs.children)b.classList.toggle('on',b.textContent===tab)
   pane.replaceChildren()
   switch(which){
    case 'Variables':
     if(!Object.keys(i.Variables).length)el(pane,'p','No variables recorded.','sub')
     for(const [k,v] of Object.entries(i.Variables))pair(pane,k,JSON.stringify(v))
     break
    case 'Path':
     i.Path.forEach((id,k)=>pair(pane,'Step '+(k+1),id+(id===i.Step&&!closed(i)?'   • Current':'')))
     break
    case 'History':{
     const history=await call(path+'/history')
     if(key!==serial||tab!==which||disposed)return
     pane.replaceChildren()
     for(const h of history.reverse())pair(pane,'r'+h.Revision+' · '+h.Action,h.Step+' · '+labels[h.Status]+' · '+date(h.At)+(h.Actor?' · '+h.Actor:'')+(h.Failure?' · '+h.Failure:''))
     break
    }
    default:
     if(inbox){
      pair(pane,'Task',name(here))
      for(const [key,v] of Object.entries(i.Variables).slice(0,6))pair(pane,key,String(v))
      if(Object.keys(i.Variables).length>6)el(pane,'small','Open Variables to see all fields.')
     }else pair(pane,closed(i)?'Last step':'Token position',name(here)+'  ·  '+kinds[here.Kind])
     if(i.Worker)pair(pane,'Worker',i.Worker)
     if(i.Due)pair(pane,'Due',date(i.Due))
     if(i.Failure)pair(pane,'Failure',i.Failure)
     pair(pane,'Last transition',date(i.At))
     pair(pane,'Instance ID',i.ID)
   }
  }
  for(const text of choices)button(tabs,text,()=>draw(text))
  diagram($('.map'),graph,(n,current,done)=>{
   tab='Node'
   for(const b of tabs.children)b.classList.remove('on')
   pane.replaceChildren()
   el(pane,'h3',name(n)+' · '+(current?'Current token':done?'Visited':i.Path.includes(n.ID)?'Cancelled':'Not visited'))
   info(n)
  })
  if(!choices.includes(tab))tab=choices[0]
  if(inbox&&i.Status==='human'){
   const footer=el(main,'footer','','row')
   const details=el(footer,'details','','grow')
   el(details,'summary','Output variables (optional)')
   const field=el(details,'textarea','{}')
   field.setAttribute('aria-label','Output variables')
   const form=[]
   if(i.Form){
    details.hidden=true
    for(const [key,type] of Object.entries(i.Form)){
     const label=el(footer,'label',key)
     const input=el(label,type==='bool'?'select':'input')
     if(type==='bool'){input.add(new Option('Choose…',''));input.add(new Option('Yes','true'));input.add(new Option('No','false'))}
     if(type==='int')input.type='number'
     form.push({input,type,key})
    }
   }
   button(footer,'Complete task',async()=>{
    const output=i.Form?Object.fromEntries(form.map(({input,type,key})=>{
     if(!input.value.trim()||type==='int'&&!Number.isSafeInteger(Number(input.value)))throw Error('Invalid '+key)
     return [key,type==='int'?Number(input.value):type==='bool'?input.value==='true':input.value]
    })):JSON.parse(field.value)
    if(!output||Array.isArray(output)||typeof output!=='object')throw Error('Output must be a JSON object.')
    const result=await call(path+'/complete',{Revision:i.Revision,Step:i.Step,Output:output})
    if(disposed)return
    options.onComplete?.(result)
    await refresh()
    if(!disposed&&!notice.textContent){notice.style.color='#08715c';notice.textContent=i.BusinessKey+' · '+labels[result.Status]}
   },'primary')
  }else if(!inbox){
   const footer=el(main,'footer','','row')
   const answer=el(footer,'small','','grow')
   if(i.Status==='human'){
    const link=el(footer,'a','Open in Inbox →')
    link.href='/inbox?'+new URLSearchParams({tenant,id})
   }
   button(footer,'Replay',async()=>{answer.textContent=(await call(path+'/replay')).verified+' transitions verified'})
   if(i.Status==='incident')button(footer,'Retry job',async()=>{await call(path+'/resolve',{Revision:i.Revision,Step:i.Step});await refresh()},'primary')
  }
  await draw(tab)
 }
 function list(){
  const q=$('input').value.trim().toLowerCase()
  const filtered=rows.filter(i=>[i.Process,i.BusinessKey,i.Step,i.ID].some(v=>v.toLowerCase().includes(q)))
  items.replaceChildren()
  $('h3').textContent=(inbox?'Tasks':'Instances')+' · '+filtered.length+(rows.length===100?' (first 100)':'')
  for(const i of filtered){
   const b=button(items,'',()=>show(i.ID,i.Step),'item')
   b.dataset.id=i.ID
   el(b,'small',(i.pinned?'Pinned · ':'')+i.Process+'  /  v'+i.Version)
   el(b,'strong',i.BusinessKey)
   el(b,'small',i.Step+'  ·  '+labels[i.Status])
  }
  const choice=filtered.find(i=>i.ID===selected)||filtered[0]
  return show(choice?.ID,choice?.Step)
 }
 async function refresh(status,follow=false){
  const ticket=++epoch
  if(!inbox&&typeof status==='string'){filter.value=status;$('input').value=''}
  if(disposed)return
  notice.textContent=''
  try{
   const result=await call('/tasks?status='+filter.value)
   if(disposed||ticket!==epoch)return
   rows=result
   const pinned=ticket===1?options.id:(follow?selected:null)
   if(pinned&&!inbox&&!rows.some(i=>i.ID===pinned)){
    const current=await call('/instances/'+encodeURIComponent(pinned))
    if(disposed||ticket!==epoch)return
    current.pinned=true
    rows=[current,...rows]
   }
   if(disposed||ticket!==epoch)return
   await options.onRefresh?.()
   if(disposed||ticket!==epoch)return
   await list()
  }catch(err){if(ticket===epoch&&!disposed){rows=[];items.replaceChildren();main.replaceChildren();error(err)}}
 }
 refresh.dispose=()=>{disposed=true;serial++}
 filter.onchange=()=>refresh()
 $('.reload').onclick=()=>refresh(null,true)
 $('input').oninput=()=>list().catch(error)
 refresh()
 return refresh
}
