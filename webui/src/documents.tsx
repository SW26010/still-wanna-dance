import {useTabMotion} from './navigation-motion';
import { useEffect, useState } from 'react';
import { Button, Link, Title2, Tab, TabList, Tooltip } from '@fluentui/react-components';
import { TermsArticle } from './terms-article';
import { request } from './api';
import { bootstrap } from './bootstrap';
import { DocumentLayout, Panel, isDocumentPage, type DocumentPage } from './ui';
import { HelpContent } from './help-content';
import { date, type UpdateStatus } from './types';

export function Documents() {
  return <DocumentLayout>{isDocumentPage(bootstrap.page)&&<DocumentContent page={bootstrap.page}/>}</DocumentLayout>;
}
export function DocumentContent({page,paths=bootstrap.paths || {}}:{page:DocumentPage;paths?:Record<string,string>}) {
  return page==='about'?<About paths={paths}/>:page==='help'?<HelpContent/>:<Terms/>;
}
function aboutTab(anchor:string) {return anchor.includes('help')?'help':anchor.includes('terms')?'terms':anchor.includes('licenses')?'licenses':'intro';}
export function AboutPage({visible,anchor,paths,onTabSelect,update,refreshUpdate,updateUnavailable}:{visible:boolean;anchor:string;paths:Record<string,string>;onTabSelect:(anchor:string)=>void;update?:UpdateStatus;refreshUpdate:()=>void;updateUnavailable:boolean}) {
  const tab=aboutTab(anchor);
  useTabMotion(visible?'about-'+tab:null);
  return <><TabList className="page-tabs" style={{flexWrap:'wrap'}} selectedValue={tab} onTabSelect={(_,v)=>onTabSelect(({intro:'/about',help:'/help',terms:'/terms',licenses:'/licenses'} as Record<string,string>)[String(v.value)])} aria-label="关于内容"><Tab id="about-intro" aria-controls="about-panel" value="intro">介绍</Tab><Tab id="about-help" aria-controls="about-panel" value="help">使用帮助</Tab><Tab id="about-terms" aria-controls="about-panel" value="terms">使用条款</Tab><Tab id="about-licenses" aria-controls="about-panel" value="licenses">许可证与声明</Tab></TabList>
    <div id="about-panel" role="tabpanel" aria-labelledby={'about-'+tab} tabIndex={0}>{tab==='intro'?<About paths={paths} heading="h2" update={update} refreshUpdate={refreshUpdate} updateUnavailable={updateUnavailable}/>:tab==='help'?<HelpContent heading={null}/>:tab==='terms'?<Terms heading="h2"/>:tab==='licenses'?<Panel title="许可证与第三方声明"><p>软件发行采用 GNU GPLv3，自有新贡献为 GPL-3.0-only；历史 MIT 授权仍有效。第三方组件按各自声明保留授权，软件许可不授予视频、音乐等内容的权利。</p><ul><li><Link href="/assets/webui/software-license.txt" target="_blank" rel="noopener">软件许可证原文</Link></li><li><Link href="/assets/webui/third-party-notices.txt" target="_blank" rel="noopener">程序第三方声明原文</Link></li><li><Link href="/assets/webui/webui-notices.txt" target="_blank" rel="noopener">WebUI 第三方声明原文</Link></li>{bootstrap.build.withMihomo&&<li><Link href="/assets/webui/zashboard-notices.txt" target="_blank" rel="noopener">zashboard 与附带资源声明</Link></li>}</ul><p>发行包的 licenses/ 还包含实际构建工具链声明及 SOURCE.txt 对应源码说明。重新分发时保留整个目录；离线分发同时附上匹配的完整对应源码。</p></Panel>:null}</div></>;
}
function About({paths,heading='h1',update,refreshUpdate,updateUnavailable=false}:{paths:Record<string,string>;heading?:'h1'|'h2';update?:UpdateStatus;refreshUpdate?:()=>void;updateUnavailable?:boolean}) {
  const build = bootstrap.build;
  const [checking,setChecking]=useState(false),[manualResult,setManualResult]=useState<UpdateStatus>();
  useEffect(()=>setManualResult(undefined),[update?.checkedAt]);
  const current=manualResult||update, busy=checking||!!update?.checking;
  const repositoryURL=current?.repositoryURL||update?.repositoryURL||bootstrap.repositoryURL;
  async function check() {
    if(busy||!refreshUpdate)return;
    setChecking(true);
    try { setManualResult(await request<UpdateStatus>('update/check',{})); }
    catch { setManualResult({checking:false,result:'unknown',reason:'failed'}); }
    finally { setChecking(false);refreshUpdate(); }
  }
  return <><Title2 as={heading}>Load failed? But I still wanna dance!</Title2><p>Still Wanna Dance（SWD）是面向 VRChat WannaDance 的视频加速与管理工具，提前准备播放内容，减少重复下载与播放等待。</p>
    <Panel><ul>
      <li><strong>全局调度</strong>：根据播放需求动态调整下载优先级，优先保障紧急任务，避免预加载对当前播放的资源争用。</li>
      <li><strong>本地复用</strong>：重复播放优先读取本地视频，按存储预算优先保留常用歌曲，减少重复下载与带宽消耗。</li>
      <li><strong>曲库管理</strong>：集中管理本地视频与歌曲收藏、屏蔽，结合请求历史与响应统计掌握实际使用情况。</li>
      <li><strong>灵活连接</strong>：默认直连并动态优选 IP，可满足绝大部分场景。也可选择外部 SOCKS5 {build.withMihomo&&'或内置 Mihomo（Clash）'}作为上游。</li>
      <li><strong>轻量界面</strong>：通过 WebUI 完成日常管理，关闭浏览器即可释放界面资源，后台加速与预加载持续运行。</li>
    </ul></Panel>
    <Panel title="版本与构建" action={<Tooltip content="在 GitHub 查看项目（新标签页）" relationship="label">
      <Link href={repositoryURL} target="_blank" rel="noopener noreferrer" appearance="subtle" style={{display:'flex'}}>
        {/* GitHub Octicons mark-github-16; MIT notice in THIRD-PARTY-NOTICES.txt. */}
        <svg width="20" height="20" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true" focusable="false"><path d="M6.766 11.328c-2.063-.25-3.516-1.734-3.516-3.656 0-.781.281-1.625.75-2.188-.203-.515-.172-1.609.063-2.062.625-.078 1.468.25 1.968.703.594-.187 1.219-.281 1.985-.281.765 0 1.39.094 1.953.265.484-.437 1.344-.765 1.969-.687.218.422.25 1.515.046 2.047.5.593.766 1.39.766 2.203 0 1.922-1.453 3.375-3.547 3.64.531.344.89 1.094.89 1.954v1.625c0 .468.391.734.86.547C13.781 14.359 16 11.53 16 8.03 16 3.61 12.406 0 7.984 0 3.563 0 0 3.61 0 8.031a7.88 7.88 0 0 0 5.172 7.422c.422.156.828-.125.828-.547v-1.25c-.219.094-.5.156-.75.156-1.031 0-1.64-.562-2.078-1.609-.172-.422-.36-.672-.719-.719-.187-.015-.25-.093-.25-.187 0-.188.313-.328.625-.328.453 0 .844.281 1.25.86.313.452.64.655 1.031.655s.641-.14 1-.5c.266-.265.47-.5.657-.656"/></svg>
      </Link>
    </Tooltip>}><dl>
      <dt>版本</dt><dd className="inline">
        <span>{build.version}</span>
        <Button size="small" appearance="subtle" disabled={!refreshUpdate||updateUnavailable||busy} disabledFocusable={!refreshUpdate||updateUnavailable||busy} onClick={()=>void check()}>检查更新</Button>
        <span role="status" aria-live="polite">
          {!refreshUpdate?'同意使用条款后可检查更新':busy?'正在检查更新…':updateUnavailable?'检查结果未知':
            current?.result==='available'&&current.latestVersion&&current.releaseURL?<>发现新版本 <Link href={current.releaseURL} target="_blank" rel="noopener noreferrer">{current.latestVersion}</Link></>:
            current?.result==='current'?<>暂无更新 · 上次检查：{date(current.checkedAt)}</>:
            current?.reason==='not_found'?'未找到正式版，检查结果未知':
            current?.reason==='version'?'当前版本无法比较':
            current?.reason==='rate_limited'?<>暂时无法检查更新。<Link href={repositoryURL+'/releases'} target="_blank" rel="noopener noreferrer">前往 GitHub 查看版本</Link></>:
            current?.reason==='failed'?'检查失败，结果未知':'检查结果未知'}
        </span>
      </dd>
      <dt>版本类型</dt><dd>{build.withMihomo?'内置 Mihomo 版':'默认版'}</dd>
      <dt>构建类型</dt><dd>{build.kind === 'formal' ? '正式发行' : build.kind === 'prerelease' ? '预发行' : build.kind === 'rebuild' ? '对应源码重建' : '开发构建'}{build.dirty ? '（含未提交修改或无法确认源码状态）' : ''}</dd>
      <dt>源码提交</dt><dd>{build.revision || '未记录'}</dd>
      <dt>构建时间（UTC）</dt><dd>{build.builtAtUtc || '未记录'}</dd>
      <dt>目标平台</dt><dd>{build.target}</dd><dt>Go 工具链</dt><dd>{build.toolchain}</dd>
    </dl></Panel>
    <Panel title="文件位置"><dl className="detail-grid"><dt>配置文件</dt><dd>{paths.Config}</dd><dt>数据库</dt><dd>{paths.Database||'尚未指定'}</dd><dt>本地视频</dt><dd>{paths.Videos||'尚未指定'}</dd><dt>程序日志</dt><dd>{paths.Log}</dd></dl></Panel>
    <Panel title="特别感谢"><ul><li>华年忆梦</li><li>逻辑XR</li><li>小新喵</li><li>小奇QAQ</li></ul></Panel>
    <small>© 2026 Still Wanna Dance contributors. GNU GPLv3.</small></>;
}
function Terms({heading='h1'}:{heading?:'h1'|'h2'}={}) {
  return <><Title2 as={heading}>使用条款</Title2>
    <p>条款版本：{bootstrap.terms?.version} · <Link href="/terms.txt" target="_blank" rel="noopener">查看／保存纯文本</Link></p>
    <TermsArticle text={bootstrap.terms?.text||''}/>
    </>;
}
