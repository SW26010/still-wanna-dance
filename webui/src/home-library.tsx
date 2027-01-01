import { useState, type ComponentProps, type ReactNode } from 'react';
import { Button, Link, Card, Title2, Table, TableHeader, TableHeaderCell, TableBody, TableRow, TableCell, Tooltip } from '@fluentui/react-components';
import { Info12Regular, Play20Filled, Stop20Filled } from '@fluentui/react-icons';
import { useApp, useResource } from './hooks';
import { Feedback, Panel, Progress, Hint, RecordDetails, StatusBadge } from './ui';
import { BlockTimeline } from './block-timeline';
import { UpstreamStatus } from './diagnostics';
import { requestOutcome } from './requests';
import { TablePagination, paginationSummary } from './data-table';
import { active, date, dated, type BatchFailurePage, type RequestRecord, type Status } from './types';

const activationPermissionHint='可能请求 Windows 管理员授权（UAC）。';
const resolutionReasons={
  mismatch:'播放域名未解析到本地视频服务，游戏可能无法使用加速。正在自动复查。',
  mixed:'播放域名同时解析到本地视频服务和其他地址，游戏可能绕过加速。正在自动复查。',
  unavailable:'暂时无法确认播放域名的系统解析结果。正在自动复查。',
};
const portState=(available:boolean,owner?:Status['portOwner'])=>available?'可用':owner?`被 ${owner.name}（PID ${owner.pid}）占用`:'不可用或被系统保留';

function GameHint() {
  const [visible,setVisible]=useState(false);
  return <Tooltip content="请在房间内将 CDN 设为 Auto、CF 或 HKG，并将播放器设为 Unity。" relationship="description" visible={visible} onVisibleChange={(_,data)=>setVisible(data.visible)}>
    <button type="button" className="game-hint" onClick={()=>setVisible(true)}>游戏提示<Info12Regular aria-hidden="true"/></button>
  </Tooltip>;
}

export function Home({visible}: {visible:boolean}) {
  const app = useApp(), s = app.status.data!, a = s.activation || {}, q = s.queue;
  const requests=useResource<{requests:RequestRecord[]}>('requests?limit=1',visible&&!app.stopped,app.revision);
  const recent=requests.data?.requests[0];
  const uncertain=!!app.status.error||app.stopped;
  const unknownReason='当前无法确认程序状态，请等待后台连接恢复。';
  const needsExitPreparation=s.activeSettings.restoreHostsOnStopOrExit && s.hosts.managed && !s.hosts.exitRestorePrepared;
  const connectionError=a.connectionError||(s.hosts.conflict?s.hosts.message:'');
  const resolutionIssue=s.running?s.gameResolution?.issue:undefined;
  const connectionFailed=resolutionIssue==='mismatch'||!!connectionError&&!s.hosts.ready;
  const needsCheck=s.hosts.readFailed||!!connectionError||needsExitPreparation||!!resolutionIssue||s.missingGameRequest;
  const connectionReason=connectionError||(needsExitPreparation?'尚未取得恢复权限，停止或退出时无法恢复直连。':'');
  const hostsMessage=(resolutionIssue||s.missingGameRequest)&&s.hosts.ready?'':s.hosts.message;
  const reasonIncludesHosts=!!hostsMessage&&connectionReason.includes(hostsMessage);
  const connectionDescription=[
    resolutionIssue&&resolutionReasons[resolutionIssue],
    s.missingGameRequest&&'游戏可能未使用 SWD 加速。已检测到播放事件，但尚未收到游戏请求。请检查游戏加速器或代理程序。',
    hostsMessage&&`hosts：${reasonIncludesHosts?connectionReason:hostsMessage}`,
    !reasonIncludesHosts&&connectionReason,
    !app.authorizationPending&&!s.hosts.ready&&!needsCheck&&activationPermissionHint,
  ].filter(Boolean).join(' ');
  const [connectionPhase,connectionColor]:[string,ComponentProps<typeof StatusBadge>['color']]=
    app.authorizationPending?['等待管理员授权','brand']:
    uncertain?['待确认','informative']:
    s.hosts.conflict?['接入冲突','danger']:
    connectionFailed?['接入失败','danger']:
    needsCheck?['需检查','warning']:
    s.hosts.ready?['已接入','success']:
    a.phase==='hosts'?['接入中','brand']:['未接入','informative'];
  const portError=s.running?'':[!s.portOK&&`HTTP 80 端口${portState(s.portOK,s.portOwner)}`,!s.httpsPortOK&&`HTTPS 443 端口${portState(s.httpsPortOK,s.httpsPortOwner)}`].filter(Boolean).join('；');
  const serviceError=s.cdnError||portError;
  const serviceReason=[s.cdnError,`HTTP 80 端口${s.running?'：正在监听':portState(s.portOK,s.portOwner)}`,`HTTPS 443 端口${s.running?'：正在转发':portState(s.httpsPortOK,s.httpsPortOwner)}`].filter(Boolean).join('；');
  const queueFailed=!!q.desired&&!q.running&&!!s.actionErrors?.queue;
  const queueError=q.running?q.logError:queueFailed?s.actionErrors?.queue:'';
  const queueReason=queueError||(q.running?(q.file?`正在监控日志：${q.file}。${q.songs?.length?`当前房间队列 ${q.songs.length} 首。`:'等待新的房间队列同步。'}`:'尚未发现 VRChat 日志，等待游戏生成日志。'):q.desired?'房间队列已启用，监控尚未就绪。':'');
  const queuePhase=uncertain?'待确认':queueError?'需检查':q.running?'监控中':q.desired?'未就绪':'已关闭';
  const processing=active(s);
  const accelerationTitle=a.phase==='stopping'?'正在停止加速':processing?'正在开启加速':s.running?'加速运行中':'加速未运行';
  const accelerationAction=s.running?'停止加速':'开始加速';
  return <div className="page-stack">
    <div className="home-cards"><UpstreamStatus visible={visible}/><Card id="activation" size="small" className="acceleration-card" tabIndex={-1}>
      <div className="toolbar spread acceleration-heading"><div className="acceleration-title"><Title2 as="h2" className={!s.running&&!processing?'acceleration-idle':undefined} aria-live="polite" aria-atomic="true">{accelerationTitle}</Title2>
        {s.running&&s.hosts.ready&&!connectionError&&!serviceError&&!processing&&!uncertain&&<span className="secondary acceleration-hints">
          <GameHint/>
          <span>可关闭浏览器，减少资源占用</span>
        </span>}</div>
        <Tooltip content={accelerationAction} relationship="label"><Button className="acceleration-action" appearance="secondary" size="large" icon={s.running?<Stop20Filled aria-hidden="true"/>:<Play20Filled aria-hidden="true"/>} aria-label={accelerationAction} disabled={app.unavailable} onClick={()=>void app.action(s.running?'activation/disable':'activation/enable')}/></Tooltip></div>
      <div className="toolbar condition-strip">
        <StatusBadge label="游戏连接" description={uncertain?unknownReason:connectionDescription} action={!uncertain&&s.hosts.ready&&needsExitPreparation?{label:'修复',onClick:()=>void app.action('hosts/prepare'),disabled:app.unavailable}:undefined} color={connectionColor}>{connectionPhase}</StatusBadge>
        <StatusBadge label="视频服务" description={uncertain?unknownReason:serviceReason} color={uncertain?'informative':serviceError?'danger':s.running?'success':a.phase==='starting'?'brand':'informative'}>{uncertain?'待确认':serviceError?'异常':s.running?'运行中':a.phase==='starting'?'启动中':'未运行'}</StatusBadge>
        <StatusBadge label="播放队列" description={uncertain?unknownReason:queueReason} color={uncertain?'informative':queueError?'warning':q.running?'success':q.desired?'warning':'informative'}>{queuePhase}</StatusBadge>
      </div>
      <div className="toolbar home-result" role="status"><span className="secondary"><Link href="#recent">最近请求</Link>：{requests.error?'暂时无法读取':!requests.data?'正在读取…':recent?`${requestOutcome(recent)} · HTTP ${recent.status||'未返回'} · ${date(recent.at)}`:'暂无记录'}</span>
      </div>
    </Card></div>
    <BlockTimeline visible={visible}/>
  </div>;
}
export function BatchPanel({storageBudget,visible}: {storageBudget:ReactNode;visible:boolean}) {
  const app=useApp(), s=app.status.data!, b=s.batch, saved=s.lastBatch;
  return <Panel id="batch" title="下载缺失视频" action={<Hint label="批量下载说明">检查当前清单中的歌曲；跳过屏蔽歌曲。按存储预算补齐。</Hint>}>
    {storageBudget}
    <div className="toolbar spread"><div className="inline"><Button disabled={app.unavailable||b.running} onClick={()=>void app.action('batch/scan')}>检查缺失视频</Button><Button appearance="primary" disabled={app.unavailable||b.running} onClick={()=>void app.action('batch/start')}>下载缺失视频</Button><Button disabled={app.unavailable||!b.running} onClick={()=>void app.action('batch/cancel')}>停止批量任务</Button></div><span role="status">{b.phase}</span></div>
    {(b.running||!!b.total)&&<><Progress value={b.checked} max={b.total} label="批量任务进度"/><span>{b.current} · 已检查 {b.checked||0}/{b.total||0} · 已有 {b.hits||0} · 缺失 {b.missing||0}{!!b.unresolved&&` · 资源待识别 ${b.unresolved}`} · 完成 {b.downloaded||0} · 跳过 {b.skipped||0} · 失败 {b.failed||0}</span></>}
    {b.target&&<span className="secondary">本次仅处理{b.target.songID?'歌曲 ID '+b.target.songID:<>资源 <span className="resource-id">{b.target.resource}</span></>}</span>}
    {dated(saved.updated)&&<div className="toolbar"><span className="secondary">上次任务：{date(saved.updated)} · 缺失 {saved.missing||0}{!!saved.unresolved&&` · 资源待识别 ${saved.unresolved}`} · 下载完成 {saved.downloaded||0}</span><RecordDetails title="上次完成的批量任务"><p>{saved.scanOnly?'检查本地文件':'下载缺失视频'} · 共 {saved.total||0} · 已有 {saved.hits||0} · 缺失 {saved.missing||0}{!!saved.unresolved&&` · 资源待识别 ${saved.unresolved}`} · 下载完成 {saved.downloaded||0}</p>{saved.catalogWarning&&<p className="wrap">{saved.catalogWarning}</p>}</RecordDetails></div>}
    {b.catalogWarning&&<Feedback error><div className="toolbar"><span>{b.catalog?.revision?'在线曲库更新失败，本次使用已有清单。':'没有可用清单，请重试更新。'}</span><Button disabled={app.unavailable||b.running} onClick={()=>void app.action('batch/scan')}>重试更新</Button><RecordDetails title="在线更新错误详情"><p className="wrap">{b.catalogWarning}</p></RecordDetails></div></Feedback>}
    {b.budgetReached&&<Feedback>视频预算不足。<Link href="#storage-settings">调整保留空间</Link>后可重新开始。</Feedback>}
    <Feedback error>{b.error||s.actionErrors?.batch}</Feedback>
    {visible&&!!b.failed&&b.id&&<BatchFailures key={b.id} id={b.id} failed={b.failed}/>}
  </Panel>;
}

function BatchFailures({id,failed}:{id:string;failed:number}) {
  const app=useApp(),[offset,setOffset]=useState(0);
  const path=`batch/failures?id=${encodeURIComponent(id)}&offset=${offset}`;
  const page=useResource<BatchFailurePage>(path,!app.stopped,failed,0,true);
  const ready=page.loadedPath===path;
  return <div>
    <Table size="small" aria-label="批量任务失败记录" aria-busy={page.loading}><TableHeader><TableRow><TableHeaderCell>歌曲</TableHeaderCell><TableHeaderCell>原因</TableHeaderCell></TableRow></TableHeader><TableBody>{page.data?.failures?.map(f=><TableRow key={f.id}><TableCell>{f.id} · {f.name}</TableCell><TableCell>{f.error}</TableCell></TableRow>)}</TableBody></Table>
    <TablePagination label="批量任务失败记录" disabled={app.stopped||!ready||!!page.error} canPrevious={offset>0} canNext={offset+50<(page.data?.total||0)} previous={()=>setOffset(value=>Math.max(0,value-50))} next={()=>setOffset(value=>value+50)} summary={page.data?paginationSummary(page.data.offset/50+1,page.data.total,50):'正在读取失败记录…'}/>
    {page.error&&<Feedback error><span>{page.error}</span><Button disabled={app.unavailable} onClick={page.refresh}>重试读取失败记录</Button></Feedback>}
  </div>;
}
