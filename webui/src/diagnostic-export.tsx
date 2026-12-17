import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {Button,Field,Input,Textarea,MessageBar,MessageBarBody} from '@fluentui/react-components';
import {request} from './api';
import {NumberInput} from './number-input';

const localTime=(at:number)=>{const d=new Date(at);return new Date(at-d.getTimezoneOffset()*60000).toISOString().slice(0,19);};
type ExportResult = {canceled:true} | {canceled?:false; path:string; partial:boolean};

export function DiagnosticExport() {
  const [from,setFrom]=useState(()=>localTime(Date.now()-86400000)),[to,setTo]=useState(()=>localTime(Date.now())),[note,setNote]=useState('');
  const [hours,setHours]=useState<string|null>('24');
  const [busy,setBusy]=useState(false),[message,setMessage]=useState(''),[error,setError]=useState(false);
  const controller=useRef<AbortController|null>(null);
  const exportButton=useRef<HTMLButtonElement>(null),focusedCancel=useRef<HTMLButtonElement|null>(null);
  useLayoutEffect(()=>{
    if(!busy&&focusedCancel.current){
      if(!focusedCancel.current.isConnected&&document.activeElement===document.body&&exportButton.current?.getClientRects().length)exportButton.current.focus();
      focusedCancel.current=null;
    }
  },[busy]);
  useEffect(()=>{
    const cancel=()=>controller.current?.abort();
    addEventListener('pagehide',cancel);
    return ()=>{removeEventListener('pagehide',cancel);cancel();};
  },[]);
  function recent(value:string) {
    setHours(value);
    const count=Number(value),now=Date.now();
    if(Number.isFinite(count)&&count>0&&count<now/3600000){setFrom(localTime(now-count*3600000));setTo(localTime(now));}
  }
  async function exportDiagnostics() {
    if(controller.current)return;
    const count=hours===null?null:Number(hours);
    if(count!==null&&(!Number.isFinite(count)||count<=0||count>=Date.now()/3600000)){setError(true);setMessage('请输入有效的最近小时数，必须大于 0。');return;}
    const end=count===null?new Date(to).getTime():Date.now(),start=count===null?new Date(from).getTime():end-count*3600000;
    if(count!==null){setFrom(localTime(start));setTo(localTime(end));}
    if(!Number.isFinite(start)||!Number.isFinite(end)||start<=0||end<=start||end>Date.now()+60000){setError(true);setMessage('请选择有效的起止时间，结束时间应晚于开始且不晚于现在。');return;}
    const abort=new AbortController();controller.current=abort;setBusy(true);setError(false);setMessage('正在导出诊断包…');
    try {
      const result=await request<ExportResult>('diagnostics/export',{from:start,to:end,note},abort.signal);
      if(result.canceled)setMessage('已取消导出。');
      else setMessage(`诊断包已保存到 ${result.path}。${result.partial?'部分资料未收集，请查看包内说明和 manifest.json。':''}`);
    } catch(e) {if(!abort.signal.aborted){setError(true);setMessage(e instanceof Error?e.message:'诊断包导出失败，请重试。');}}
    finally {setBusy(false);controller.current=null;}
  }
  return <section className="form-grid diagnostic-export" aria-label="收集诊断信息">
      <div className="diagnostic-range">
        <div className="diagnostic-dates">
          <Field label="开始时间"><Input type="datetime-local" step={1} value={from} disabled={busy} onChange={(_,v)=>{setFrom(v.value);setHours(null);}}/></Field>
          <Field label="结束时间"><Input type="datetime-local" step={1} value={to} disabled={busy} onChange={(_,v)=>{setTo(v.value);setHours(null);}}/></Field>
        </div>
        <Field className="diagnostic-hours" label="最近" orientation="horizontal"><NumberInput aria-label="最近小时数" value={hours??''} min={0.01} precision={2} unit="小时" stepLabel="最近小时数" placeholder="自定义" disabled={busy} onChange={recent}/></Field>
      </div>
      <Field label="问题说明（可选）"><Textarea value={note} maxLength={2000} disabled={busy} placeholder="例如：发生了什么、当时正在做什么" onChange={(_,v)=>setNote(v.value)}/></Field>
      <p className="secondary">分享前请检查包内的个人路径、玩家、房间和链接等信息，勿分享密码或代理凭据。</p>
      {message&&<MessageBar intent={error?'error':'info'}><MessageBarBody><span role="status">{message}</span></MessageBarBody></MessageBar>}
      <div className="actions"><Button ref={exportButton} appearance="primary" aria-haspopup="dialog" disabled={busy} onClick={()=>void exportDiagnostics()}>{busy?'正在导出…':'导出诊断包'}</Button>{busy&&<Button onFocus={event=>{focusedCancel.current=event.currentTarget;}} onClick={()=>{controller.current?.abort();setMessage('已取消导出。');}}>取消</Button>}</div>
  </section>;
}
