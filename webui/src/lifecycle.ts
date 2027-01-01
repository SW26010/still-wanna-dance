import {useEffect,useRef,useState} from 'react';

export type ShutdownAction = 'exit' | 'restart';
export const isShutdownAction=(value:unknown):value is ShutdownAction=>value==='exit'||value==='restart';

// Includes hidden pages and pages without status polling. Only a valid
// snapshot confirms recovery, not a handshake followed by another disconnect.
export function useLifecycle(shutdownConfirmed:boolean, receive:(action:ShutdownAction)=>void) {
  const [authorizationPending,setAuthorizationPending]=useState('');
  const receiver=useRef(receive);
  receiver.current=receive;
  useEffect(()=>{
    if(shutdownConfirmed)return;
    let socket:WebSocket|undefined,retry:ReturnType<typeof setTimeout>|undefined;
    let delay=1000,disposed=false;
    const disconnect=()=>{
      clearTimeout(retry);
      const current=socket;socket=undefined;current?.close();
      setAuthorizationPending('');
    };
    const connect=()=>{
      if(disposed||socket)return;
      clearTimeout(retry);
      const url=new URL('/api/lifecycle',location.href);url.protocol=url.protocol==='https:'?'wss:':'ws:';
      const current=socket=new WebSocket(url);
      const lost=()=>{
        if(socket!==current)return;
        disconnect();
        retry=setTimeout(connect,delay);
        delay=Math.min(delay*2,10000);
      };
      current.onmessage=event=>{
        if(socket!==current||disposed)return;
        try {
          const {action,authorizationPending}=JSON.parse(event.data);
          if(isShutdownAction(action)){
            disposed=true;disconnect();receiver.current(action);
          }else if(action==='running'){
            delay=1000;
            setAuthorizationPending(typeof authorizationPending==='string'?authorizationPending:'');
          }else lost();
        }catch{lost();}
      };
      current.onclose=lost;
    };
    connect();addEventListener('pagehide',disconnect);addEventListener('pageshow',connect);
    return()=>{disposed=true;disconnect();removeEventListener('pagehide',disconnect);removeEventListener('pageshow',connect);};
  },[shutdownConfirmed]);
  return authorizationPending;
}
