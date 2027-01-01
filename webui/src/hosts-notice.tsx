import {useEffect,useRef,useState} from 'react';
import {Button,Dialog,DialogBody,DialogContent,DialogSurface,DialogTitle,DialogTrigger} from '@fluentui/react-components';
import {Dismiss20Regular} from '@fluentui/react-icons';
import {request} from './api';
import {useApp} from './hooks';
import {Notification,Progress} from './ui';

export function AuthorizationProgress() {
  return <>
    <p>请在 Windows 授权窗口中选择「是」继续，或选择「否」取消。</p>
    <Progress label="正在等待 Windows 授权结果"/>
  </>;
}

export function HostsAuthorizationDialog() {
  const {authorizationPending}=useApp();
  const [dismissed,setDismissed]=useState('');
  return <Dialog open={!!authorizationPending&&authorizationPending!==dismissed}
    onOpenChange={(_,data)=>{if(!data.open)setDismissed(authorizationPending);}}>
    <DialogSurface><DialogBody>
      <DialogTitle action={<DialogTrigger action="close">
        <Button appearance="subtle" icon={<Dismiss20Regular/>} aria-label="收起授权提示"/>
      </DialogTrigger>}>等待管理员授权</DialogTitle>
      <DialogContent><AuthorizationProgress/></DialogContent>
    </DialogBody></DialogSurface>
  </Dialog>;
}

export function VideoImportSuggestion() {
  const app=useApp();
  const [dismissed,setDismissed]=useState(false),[pending,setPending]=useState(false),[error,setError]=useState('');
  async function acknowledge(navigate=false) {
    if(pending||app.unavailable)return;
    setPending(true);setError('');
    try {
      await request('import/dismiss-suggestion',{});
      setDismissed(true);app.refresh();
      if(navigate) {
        if(location.hash==='#video-import') {
          const target=document.getElementById('video-import');target?.focus({preventScroll:true});target?.scrollIntoView();
        } else location.hash='video-import';
      }
      else document.getElementById('main')?.focus({preventScroll:true});
    } catch {setError('未能关闭提示，请重试。');}
    finally {setPending(false);}
  }
  if(!app.status.data?.videoImportSuggested||dismissed||app.stopped)return null;
  return <Notification message="已有本地视频？" persistent
    body={<>可以导入 SWD 复用，减少重复下载。原视频会保留，同一分区无需重复存储。{error&&<p role="alert">{error}</p>}</>}
    action={{href:'#video-import',label:'前往导入',onClick:event=>{event.preventDefault();void acknowledge(true);}}}
    onDismiss={()=>void acknowledge()} dismissLabel="不再提示" disabled={pending||app.unavailable}/>;
}

export function HostsAuthorizationNotice({authorizationID,managed}:{authorizationID?:string;managed:boolean}) {
  const [noticeID,setNoticeID]=useState('');
  const seen=useRef('');
  useEffect(()=>{
    if(!authorizationID){setNoticeID('');return;}
    if(!managed)setNoticeID('');
    if(seen.current===authorizationID)return;
    seen.current=authorizationID;
    // Acknowledge this authorization across reloads in the same tab.
    try {
      if(sessionStorage.getItem('swd-hosts-authorization')===authorizationID)return;
      sessionStorage.setItem('swd-hosts-authorization',authorizationID);
    }catch{ /* Storage is optional; keep the notice and in-page deduplication. */ }
    setNoticeID(managed?authorizationID:'');
  },[authorizationID,managed]);
  return noticeID&&authorizationID&&managed?<Notification key={noticeID}
    message="可在退出后保留游戏接入"
    body={<>下次启动加速可无需UAC。<br/>可在设置中关闭“停止加速或退出时恢复游戏直连”。</>}
    action={{href:'#restoreHostsOnStopOrExit',label:'打开退出设置'}}/>:null;
}
