import {useEffect,useRef,useState} from 'react';
import {Button,Dialog,DialogActions,DialogBody,DialogContent,DialogSurface,DialogTitle,Link,Tooltip} from '@fluentui/react-components';
import {request} from './api';
import {useApp,useFocusRecovery,useResource} from './hooks';
import {Feedback} from './ui';
import {TermsArticle} from './terms-article';
import {AuthorizationProgress} from './hosts-notice';

interface Terms {text:string;version:string;sha256:string;accepted:boolean;hostsManaged?:boolean|null;needsConfirmation?:boolean;versionChanged?:boolean;receiptReadError?:string}

export function TermsConsent({onAccepted}:{onAccepted:()=>void}) {
  const app=useApp(), [terms,setTerms]=useState<Terms>(), [loading,setLoading]=useState(true), [busy,setBusy]=useState(false), [error,setError]=useState('');
  const mounted=useRef(true), lock=useRef(false);
  const {ref:feedback,onFocusCapture}=useFocusRecovery();
  const disabled=busy||app.busy||!!app.authorizationPending||app.stopped;
  const hostsUnknown=terms?.hostsManaged===null, shouldRecheck=hostsUnknown&&!disabled;
  const {data:recheck}=useResource<Terms>('terms/current',shouldRecheck);
  useEffect(()=>{
    if(!shouldRecheck||!recheck)return;
    if(recheck.accepted)onAccepted();
    else if(typeof recheck.hostsManaged==='boolean'){
      setTerms(current=>current&&{...current,hostsManaged:recheck.hostsManaged});
    }
  },[shouldRecheck,recheck,onAccepted]);
  const termsError=app.stopped?'':error;
  const message=app.authorizationPending?'等待管理员授权':termsError||app.message;
  async function load() {
    setLoading(true);setError('');
    try {
      const current=await request<Terms>('terms/current');
      if(!mounted.current)return;
      if(current.accepted)onAccepted();
      else if(current.text?.trim())setTerms(current);
      else setError('条款正文为空，请重新读取。');
    } catch(e) {if(mounted.current)setError('条款暂时无法载入：'+String(e));}
    finally {if(mounted.current)setLoading(false);}
  }
  useEffect(()=>{mounted.current=true;void load();return()=>{mounted.current=false;};},[]);
  useEffect(()=>{
    if(message)feedback.current?.scrollIntoView({block:'nearest'});
  },[message]);
  async function restore() {
    if(!terms?.hostsManaged||disabled)return;
    setError('');
    if(await app.action('activation/restore')&&mounted.current){
      setTerms({...terms,hostsManaged:false});
      feedback.current?.focus();
    }
  }
  async function accept() {
    if(!terms||lock.current||disabled)return;
    lock.current=true;setBusy(true);setError('');app.setMessage('');
    try {
      const result=await request<{warning?:string}>('terms/accept',{version:terms.version,sha256:terms.sha256,agree:true,contentRights:true});
      if(mounted.current){if(result.warning)app.setMessage(result.warning,undefined,true);onAccepted();}
    } catch(e) {if(mounted.current)setError('条款确认未保存：'+String(e));}
    finally {lock.current=false;if(mounted.current)setBusy(false);}
  }
  const restoreButton=<Button appearance="subtle" disabledFocusable={disabled||hostsUnknown} onClick={()=>void restore()}>恢复游戏直连</Button>;
  return <Dialog open modalType="alert"><DialogSurface><DialogBody>
    <DialogTitle>使用条款</DialogTitle><DialogContent>
      {terms?.receiptReadError
        ? !error&&<Feedback error>{terms.receiptReadError}</Feedback>
        : terms?.needsConfirmation&&<Feedback>{terms.versionChanged
          ? '使用条款已更新，请重新阅读并确认。'
          : '之前的同意记录无法验证，请重新阅读并确认。'}</Feedback>}
      {loading?<p>正在读取条款…</p>:terms&&<TermsArticle text={terms.text}/>}
      <p>同意后，SWD 会按启动设置运行。开启加速可能需要管理员授权。</p>
      <div className="actions"><Link href="/terms.txt" target="_blank" rel="noopener">查看／保存纯文本</Link><Link href="/help" target="_blank" rel="noopener">使用帮助（新窗口）</Link></div>
      <div ref={feedback} tabIndex={-1}><Feedback error={!app.authorizationPending&&(!!termsError||app.messageError)}>
        {app.authorizationPending?<><strong>{message}</strong><AuthorizationProgress/></>:message}
      </Feedback></div>
    </DialogContent>
    {(terms?.hostsManaged||hostsUnknown)&&<DialogActions position="start" onFocusCapture={onFocusCapture}>
      {hostsUnknown?<Tooltip content="暂时无法确认游戏接入状态" relationship="description">{restoreButton}</Tooltip>:restoreButton}
    </DialogActions>}
    <DialogActions>
      <Button disabled={disabled} onClick={()=>void app.action('exit')}>不同意并退出</Button>
      {!terms&&<Button disabled={loading||app.stopped} onClick={()=>void load()}>重新读取条款</Button>}
      <Button appearance="primary" disabled={loading||!terms||disabled} onClick={()=>void accept()}>同意完整条款</Button>
    </DialogActions>
  </DialogBody></DialogSurface></Dialog>;
}
