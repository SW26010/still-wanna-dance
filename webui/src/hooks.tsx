import { useCallback, useEffect, useLayoutEffect, useRef, useState, createContext, useContext, type ReactNode, type FocusEvent, type RefObject } from 'react';
import { Button, Dialog, DialogSurface, DialogBody, DialogTitle, DialogContent, DialogActions } from '@fluentui/react-components';
import { APIError, request, hostsActionTimeout, hostsActionPending, unconfirmedAction } from './api';
import { bootstrap } from './bootstrap';
import { active, type Status } from './types';
import { usePageFeedback } from './page-feedback';
import {isShutdownAction,useLifecycle,type ShutdownAction} from './lifecycle';

export function useElementVisible(ref: RefObject<Element | null>) {
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    let inView = false;
    const update = () => setVisible(inView && !document.hidden);
    const observer = new IntersectionObserver(entries => {
      // Scrolling or resizing can queue more than one transition for the same element.
      inView = entries[entries.length - 1].isIntersecting;
      update();
    });
    observer.observe(ref.current!);
    document.addEventListener('visibilitychange', update);
    return () => {
      observer.disconnect();
      document.removeEventListener('visibilitychange', update);
    };
  }, [ref]);
  return visible;
}

// A browser preference shared across tabs, valid only for this SWD run.
export function useRunToggle(key:string) {
  const read=useCallback(()=>{
    try {return localStorage.getItem(key)===bootstrap.token;}
    catch {return false;}
  },[key]);
  const [value,setValue]=useState(read);
  useEffect(()=>{
    const sync=(event:StorageEvent)=>{if(event.key===key||event.key===null)setValue(read());};
    addEventListener('storage',sync);
    return()=>removeEventListener('storage',sync);
  },[key,read]);
  const toggle=()=>{
    const next=!value;setValue(next);
    try {
      if(next)localStorage.setItem(key,bootstrap.token);
      else localStorage.removeItem(key);
    }catch{/* Keep the in-page choice if browser storage is unavailable. */}
  };
  return [value,toggle] as const;
}

// When an update removes or hides the focused control, return to its region.
export function useFocusRecovery() {
  const ref=useRef<HTMLDivElement>(null), focused=useRef<HTMLElement>(null);
  useLayoutEffect(()=>{
    if(focused.current && (!focused.current.isConnected || !focused.current.getClientRects().length)){
      if(document.activeElement===document.body || document.activeElement===focused.current)ref.current?.focus();
      focused.current=null;
    }
  });
  return {ref,onFocusCapture:(event:FocusEvent<HTMLDivElement>)=>{focused.current=event.target as HTMLElement;}};
}

// A subscription invalidates on connection (and reconnection), then on change.
export type ResourceSubscription = (invalidate:()=>void)=>()=>void;

// One request at a time, abort stale reads on route/save/pause, suspend hidden tabs.
export function useResource<T>(path: string, enabled = true, revision = 0, interval: number | ((data:T)=>number) = 5000, retain = false, subscribe?:ResourceSubscription, onRead?:()=>void) {
  const [data, setData] = useState<T>(), [error, setError] = useState(''), [loading, setLoading] = useState(false);
  const [errorCode,setErrorCode]=useState<string>();
  const [loadedRevision, setLoadedRevision] = useState<number>();
  const [loadedAt, setLoadedAt] = useState<number>();
  const [loadedPath,setLoadedPath]=useState<string>();
  const [refreshKey, setRefreshKey] = useState(0);
  const refresh = useCallback(() => setRefreshKey(v => v + 1), []);
  useEffect(() => {
    if (!enabled) return;
    let disposed = false, pending = false, rerun = false, timer: ReturnType<typeof setTimeout>;
    // Keep following observed active work through transient read failures.
    let delay = typeof interval === 'number' ? interval : 0;
    const controller = new AbortController();
    const run = async () => {
      clearTimeout(timer);
      if (disposed || document.hidden) return;
      if (pending) { rerun = true; return; }
      pending = true; setLoading(true);
      try {
        onRead?.();
        const next = await request<T>(path, undefined, AbortSignal.any([controller.signal, AbortSignal.timeout(35000)]));
        if (!disposed) { setData(next); setLoadedPath(path); setLoadedRevision(revision); setLoadedAt(Date.now()); setError(''); setErrorCode(undefined); delay = typeof interval === 'number' ? interval : interval(next); }
      } catch (e) { if (!disposed) { setError(String(e)); setErrorCode(e instanceof APIError?e.code:undefined); if (!retain) setData(undefined); } }
      finally {
        pending = false;
        if (!disposed) { setLoading(false); if (rerun) { rerun = false; void run(); } else if (delay > 0) timer = setTimeout(run, delay); }
      }
    };
    if (subscribe) {
      // The subscription owns transport visibility, page lifecycle and retries.
      setLoading(true);
      const unsubscribe=subscribe(()=>void run());
      return () => { disposed=true;clearTimeout(timer);unsubscribe();controller.abort(); };
    }
    const visibility = () => { if (document.hidden) clearTimeout(timer); else void run(); };
    void run(); document.addEventListener('visibilitychange', visibility);
    return () => { disposed=true;clearTimeout(timer);controller.abort();document.removeEventListener('visibilitychange',visibility); };
  }, [path, enabled, revision, refreshKey, interval, retain, subscribe, onRead]);
  return { data, error, errorCode, loading, refresh, loadedRevision, loadedAt,loadedPath };
}

export function useConfirmation() {
  const [prompt, setPrompt] = useState<{title: string; content: ReactNode; confirmLabel:string}>();
  const resolve = useRef<(answer: boolean) => void>(() => {});
  const confirm = (title: string, content: ReactNode, confirmLabel='确认') => new Promise<boolean>(done => { resolve.current(false); resolve.current = done; setPrompt({title, content, confirmLabel}); });
  const close = (answer: boolean) => { resolve.current(answer); setPrompt(undefined); };
  useEffect(() => () => resolve.current(false), []);
  const dialog = <Dialog open={!!prompt} onOpenChange={(_, d) => { if (!d.open) close(false); }}><DialogSurface>
    <DialogBody><DialogTitle>{prompt?.title}</DialogTitle><DialogContent>{prompt?.content}</DialogContent>
    <DialogActions><Button onClick={() => close(false)}>取消</Button><Button appearance="primary" onClick={() => close(true)}>{prompt?.confirmLabel}</Button></DialogActions></DialogBody>
  </DialogSurface></Dialog>;
  return {confirm, dialog};
}

export async function reconnect(signal:AbortSignal) {
  const end = Date.now() + 60000;
  while (!signal.aborted && Date.now() < end) {
    try {
      const response = await fetch('/', {cache: 'no-store', signal: AbortSignal.any([signal,AbortSignal.timeout(2000)])});
      const doc = new DOMParser().parseFromString(await response.text(), 'text/html');
      const token = doc.querySelector<HTMLMetaElement>('meta[name="swd-token"]')?.content;
      if (!signal.aborted && response.ok && token && token !== bootstrap.token) { location.reload(); return; }
    } catch { /* Listener is unavailable during restart. */ }
    await new Promise(r => setTimeout(r, 500));
  }
  if(!signal.aborted)throw new Error('60 秒内未连接到新进程。请刷新页面并核对日志，勿重复提交原操作。');
}

const actionMessages: Record<string,string> = {
  settings:'设置已保存。',
  'settings/theme':'主题已应用。',
  'activation/enable':'视频加速已开启。',
  'activation/disable':'视频加速已停止。',
  'hosts/prepare':'恢复权限已准备。',
  'batch/scan':'已开始检查缺失视频。', 'batch/start':'已开始下载缺失视频。',
  'batch/cancel':'已请求停止批量任务。', 'inventory/scan':'已开始更新曲库。',
  'import/start':'已开始扫描并导入视频。', 'import/cleanup':'已处理源文件清理，请查看导入结果。',
};
export function useConsole(enabled: boolean, page: string) {
  const [revision, setRevision] = useState(0), [busy, setBusy] = useState(false), [stopped, setStopped] = useState(false);
  const feedback = usePageFeedback<{text:string;error:boolean}>(page);
  const setMessage = (text:string,destination?:string,error=false)=>feedback.setValue({text,error},destination);
  const message = feedback.value?.text || '';
  const messageError=feedback.value?.error || false;
  const [dirtySettings,setDirtySettings]=useState<Set<string>>(()=>new Set());
  const setSettingsDirty=useCallback((section:string,dirty:boolean)=>setDirtySettings(previous=>{
    if(previous.has(section)===dirty)return previous;
    const next=new Set(previous);if(dirty)next.add(section);else next.delete(section);return next;
  }),[]);
  const lock = useRef(false);
  const status = useResource<Status>(page === 'network' ? 'status?view=network' : 'status?view=summary', enabled && !stopped, revision, 5000, true);
  const shutdown=useRef<ShutdownAction|null>(null),restartWait=useRef<{controller:AbortController;done:Promise<void>}|null>(null);
  useEffect(()=>()=>restartWait.current?.controller.abort(),[]);
  function waitForRestart() {
    if(!restartWait.current){
      const controller=new AbortController();
      const done=reconnect(controller.signal).catch(problem=>{if(!controller.signal.aborted)setMessage(String(problem),undefined,true);});
      restartWait.current={controller,done};
    }
    return restartWait.current.done;
  }
  function acceptShutdown(action:ShutdownAction) {
    if(shutdown.current)return restartWait.current?.done;
    shutdown.current=action;setStopped(true);
    if(action==='exit'){
      restartWait.current?.controller.abort();
      setMessage('正在退出应用并处理游戏连接。');
    }else{
      setMessage('正在重启 SWD，连接恢复后网页会自动刷新。');
      return waitForRestart();
    }
  }
  useLifecycle(shutdown.current!==null,status.data,action=>{void acceptShutdown(action);});
  const refresh = () => { setRevision(v => v + 1); };
  const confirmation = useConfirmation();
  async function action(path: string, body: unknown = {}, onError?:(error:APIError)=>boolean): Promise<boolean> {
    if (lock.current || stopped || shutdown.current) return false;
    if (path === 'restart' && status.data?.import.running && !await confirmation.confirm('导入仍在运行', '现在重启会中断导入。')) return false;
    if (lock.current || stopped || shutdown.current) return false;
    lock.current = true; setBusy(true);
    const hosts = path === 'activation/enable';
    const restoreDirect = path === 'activation/restore';
    const restorePermission = path === 'hosts/prepare' || path === 'settings' && typeof body === 'object' && body !== null && 'restoreHostsOnStopOrExit' in body && body.restoreHostsOnStopOrExit === true && status.data?.settings.restoreHostsOnStopOrExit !== true;
    setMessage(hosts ? hostsActionPending : restoreDirect ? '正在恢复游戏直连，请留意管理员授权。' : restorePermission ? '正在准备退出恢复权限，请留意管理员授权。' : '正在处理…');
    try {
      const result=await request<{action?:unknown;restored?:boolean}>(path, body, AbortSignal.timeout(hosts || restorePermission || restoreDirect ? hostsActionTimeout : 30000));
      if(shutdown.current)return true;
      if(path==='exit'||path==='restart'){
        if(!isShutdownAction(result.action))throw new Error('Invalid shutdown acknowledgement');
        await acceptShutdown(result.action);return true;
      }
      if(restoreDirect){
        if(typeof result.restored!=='boolean')throw new Error('Invalid restoration acknowledgement');
        const outcome=result.restored?'已移除 SWD 托管的游戏映射。':'未发现 SWD 接入，无需恢复。';
        setMessage(enabled?outcome+'可以退出程序后卸载。':outcome);
        return true;
      }
      setMessage(actionMessages[path] || (path.startsWith('upstream/check') ? '网络检测已开始，请查看检测结果。' : '请求已接受，请查看当前任务状态。')); return true;
    } catch (e) {
      if(shutdown.current)return true;
      if(e instanceof APIError&&onError?.(e)){setMessage('');return false;}
      if (path === 'restart' && !(e instanceof APIError)) {
        setStopped(true); setMessage('重启响应未确认，正在等待新进程…');
        await waitForRestart();return false;
      }
      // A declined repair leaves the connection warning available for retry.
      // Unknown outcomes still need the shared timeout/connection-loss notice.
      setMessage(e instanceof APIError ? path==='hosts/prepare'&&e.code==='uac_canceled'?'':e.message : unconfirmedAction,undefined,true); return false;
    } finally { lock.current = false; setBusy(false); refresh(); }
  }
  return { status, revision, busy, stopped, dirtySettings, setSettingsDirty, message, messageError, setMessage, refresh, action, confirm: confirmation.confirm, dialog: confirmation.dialog,
    unavailable: busy || stopped || !status.data || !!status.error || active(status.data) };
}
type ConsoleModel = ReturnType<typeof useConsole>;
export const ConsoleContext = createContext<ConsoleModel | null>(null);
export const useApp = () => { const model = useContext(ConsoleContext); if (!model) throw new Error('Missing console provider'); return model; };
