import {mount} from './monitor.js'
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
    complete:(task,output={})=>call('/instances/'+encodeURIComponent(task.ID)+'/complete',{Revision:task.Revision,Step:task.Step,Output:output})
  }
}

export function modeler(target,options){
  client(options) // validate tenant before mounting
  const frame=document.createElement('iframe')
  frame.title='Orvex Modeler'
  frame.style.cssText='width:100%;height:900px;border:0'
  frame.orvexToken=options.token || (()=>'')
  frame.src='/modeler?embedded=1&tenant='+encodeURIComponent(options.tenant)
  const receive=event=>{
    if(event.origin===location.origin && event.source===frame.contentWindow && event.data?.type==='orvex:deployed'){
      options.onDeploy?.(event.data.deployment)
    }
  }
  window.addEventListener('message',receive)
  target.replaceChildren(frame)
  return ()=>{window.removeEventListener('message',receive); frame.remove()}
}
export const designer=modeler

export function inbox(target,options){
  return mount(target,{...options,inbox:true})
}
