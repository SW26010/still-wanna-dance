import {test,expect,type Locator,type Page} from '@playwright/test';
import {mockAPI, choosePath} from './api';
import type {LibraryPage,LibraryResource,SongPolicy} from '../src/types';

test('only an explicit local video check requests an inventory scan',async({page})=>{
  await libraryFixture(page);
  let scans=0;
  await page.route('**/api/library/scan',async route=>{scans++;await route.fulfill({json:{ok:true}});});
  await page.goto('/#/library');
  await expect(page.getByRole('table',{name:'曲库歌曲'})).toBeVisible();
  expect(scans).toBe(0);
  await page.getByRole('button',{name:'检查本地视频',exact:true}).click();
  await expect.poll(()=>scans).toBe(1);
  await expect(page.getByRole('button',{name:'检查本地视频',exact:true})).toBeEnabled();
  await page.getByRole('tab',{name:'按资源',exact:true}).click();
  await expect(page.getByRole('table',{name:'曲库资源'})).toBeVisible();
  expect(scans).toBe(1);
});

test('a failed local video check reloads unavailable storage and clears saved state',async({page})=>{
  const {songs,resources}=await libraryFixture(page);
  let unavailable=false;
  await page.route('**/api/library/scan',async route=>{
    unavailable=true;
    await route.fulfill({status:400,json:{error:'视频目录已掉线'}});
  });
  await page.route('**/api/library?**',async route=>{
    if(!unavailable)return route.fallback();
    await route.fulfill({json:{storageID:'fixture',databaseID:'fixture-db',videoError:'视频目录已掉线',songs,
      resources:Object.fromEntries(Object.entries(resources).map(([key,value])=>[key,{...value,local:null}])),
      keys:Object.keys(resources),total:songs.length,fileCount:0,totalBytes:0} satisfies LibraryPage});
  });
  await page.goto('/#/library');
  const table=page.getByRole('table',{name:'曲库歌曲'}),local=page.getByRole('group',{name:'本地视频',exact:true});
  await expect(table.getByText('已保存',{exact:true})).toHaveCount(2);
  await expect(local).toContainText('1 个');
  await page.getByRole('button',{name:'检查本地视频',exact:true}).click();
  await expect(page.getByText('视频目录不可用，本地视频状态未知。',{exact:false})).toBeVisible();
  await expect(local.getByText('—',{exact:true})).toBeVisible();
  await expect(table.getByText('已保存',{exact:true})).toHaveCount(0);
  await expect(table.getByText('未知',{exact:true})).toHaveCount(3);
  await expect(table.getByRole('button',{name:'预览',exact:true}).first()).toBeDisabled();
});

test('preview retries an expired GET instead of reporting an unsupported video',async({page})=>{
  await libraryFixture(page);
  let requests=0;
  await page.route('**/api/library/preview',route=>route.fulfill({json:{url:'/media/preview?expired'}}));
  await page.route('**/media/preview?**',async route=>{
    requests++;
    if(requests===1)await route.fulfill({status:504,body:'Gateway Timeout'});
    else await route.abort('connectionreset');
  });
  await page.goto('/#/library');
  await page.getByRole('table',{name:'曲库歌曲'}).getByRole('button',{name:'预览',exact:true}).first().click();
  await expect.poll(()=>requests,{timeout:5000}).toBeGreaterThan(1);
  await expect(page.getByRole('dialog')).not.toContainText('编码不受支持');
  await page.getByRole('button',{name:'关闭预览',exact:true}).click();
  const stopped=requests;
  await page.waitForTimeout(1500);
  expect(requests).toBe(stopped);
});

test('preview bounds retries when the media remains unavailable',async({page})=>{
  await libraryFixture(page);
  let requests=0;
  await page.route('**/api/library/preview',route=>route.fulfill({json:{url:'/media/preview?unavailable'}}));
  await page.route('**/media/preview?**',async route=>{requests++;await route.fulfill({status:504,body:'Gateway Timeout'});});
  await page.goto('/#/library');
  await page.getByRole('table',{name:'曲库歌曲'}).getByRole('button',{name:'预览',exact:true}).first().click();
  await expect(page.getByRole('dialog')).toContainText('自动重试未成功',{timeout:10000});
  expect(requests).toBe(4);
  await page.clock.install();await page.clock.runFor(30000);
  expect(requests).toBe(4);
});

test('preview is lazy, uses the selected entry, and releases its native source',async({page})=>{
  await libraryFixture(page);
  const preparations:unknown[]=[],media:string[]=[];
  await page.route('**/api/library/preview',async route=>{preparations.push(route.request().postDataJSON());await route.fulfill({json:{url:'/media/preview?fixture=1'}});});
  await page.route('**/media/preview?**',async route=>{media.push(route.request().url());await route.fulfill({status:502,body:'unavailable'});});
  await page.goto('/#/library');
  const songs=page.getByRole('table',{name:'曲库歌曲'});
  await expect(songs.getByRole('button',{name:'预览',exact:true})).toHaveCount(3);
  expect(preparations).toEqual([]);expect(media).toEqual([]);
  await songs.getByRole('button',{name:'预览',exact:true}).first().click();
  const player=page.getByLabel('曲库预览播放器');
  await expect(player).toHaveAttribute('src','/media/preview?fixture=1');
  expect(preparations[0]).toEqual({storageID:'fixture',songID:'1'});
  const old=await player.elementHandle();
  await page.keyboard.press('Escape');
  await expect(player).toHaveCount(0);
  expect(await old!.evaluate(v=>v.getAttribute('src'))).toBeNull();
  await page.getByRole('tab',{name:'按资源'}).click();
  await page.getByRole('table',{name:'曲库资源'}).getByRole('button',{name:'预览',exact:true}).last().click();
  await expect(player).toHaveAttribute('src','/media/preview?fixture=1');
  expect(preparations.at(-1)).toEqual({storageID:'fixture',resource:missing});
  const resourcePlayer=await player.elementHandle();
  await page.evaluate(()=>{location.hash='/history';});
  await expect(player).toHaveCount(0);
  expect(await resourcePlayer!.evaluate(v=>v.getAttribute('src'))).toBeNull();
});

test('preview remembers volume and mute independently for the current program run',async({page,context})=>{
  const storageKey='swd-library-preview-volume-run';
  const sampleRate=8000;
  const wav=Buffer.alloc(44+sampleRate*2);
  wav.write('RIFF');wav.writeUInt32LE(wav.length-8,4);wav.write('WAVEfmt ',8);
  wav.writeUInt32LE(16,16);wav.writeUInt16LE(1,20);wav.writeUInt16LE(1,22);
  wav.writeUInt32LE(sampleRate,24);wav.writeUInt32LE(sampleRate*2,28);
  wav.writeUInt16LE(2,32);wav.writeUInt16LE(16,34);
  wav.write('data',36);wav.writeUInt32LE(wav.length-44,40);
  for(let sample=0;sample<sampleRate;sample++){
    wav.writeInt16LE(Math.round(30000*Math.sin(2*Math.PI*440*sample/sampleRate)),44+2*sample);
  }
  const prepare=async(tab:Page)=>{
    await libraryFixture(tab);
    await tab.route('**/api/library/preview',route=>route.fulfill({json:{url:'/media/preview?volume'}}));
    await tab.route('**/media/preview?volume',route=>route.fulfill({contentType:'audio/wav',body:wav}));
    await tab.addInitScript(()=>document.addEventListener('playing',event=>{
      if(event.target instanceof HTMLVideoElement){
        event.target.dataset.startVolume=String(event.target.volume);
        event.target.dataset.startMuted=String(event.target.muted);
      }
    },{capture:true}));
    await tab.goto('/#/library');
  };
  const open=async(tab:Page,volume:number,table='曲库歌曲',muted=false)=>{
    await tab.getByRole('table',{name:table}).getByRole('button',{name:'预览',exact:true}).first().click();
    const player=tab.getByLabel('曲库预览播放器');
    await expect(player).toHaveAttribute('data-start-volume',String(volume));
    await expect(player).toHaveAttribute('data-start-muted',String(muted));
    return player;
  };
  const close=(tab:Page)=>tab.getByRole('button',{name:'关闭预览',exact:true}).click();

  await prepare(page);
  const player=await open(page,0.5);
  await player.evaluate((video:HTMLVideoElement)=>{video.volume=0.18;video.muted=true;});
  await close(page);
  await page.getByRole('tab',{name:'按资源',exact:true}).click();
  await open(page,0.18,'曲库资源',true);
  await page.reload();
  await open(page,0.18,'曲库资源',true);
  await page.close();

  const reopened=await context.newPage();
  await prepare(reopened);
  const reopenedPlayer=await open(reopened,0.18,'曲库歌曲',true);
  await reopenedPlayer.evaluate((video:HTMLVideoElement)=>{video.muted=false;});
  await close(reopened);
  const unmuted=await open(reopened,0.18);
  await unmuted.evaluate((video:HTMLVideoElement)=>{video.volume=0;});
  const other=await context.newPage();
  await prepare(other);
  await open(other,0);
  await close(other);
  await other.evaluate(key=>{
    const saved=JSON.parse(localStorage.getItem(key)!);
    localStorage.setItem(key,JSON.stringify({...saved,run:'previous-run'}));
    localStorage.setItem('swd-library-preview-muted-run','previous-run');
  },storageKey);
  await other.addInitScript(()=>{
    const write=Storage.prototype.setItem;
    Storage.prototype.setItem=function(key,value){
      if(key.startsWith('swd-library-preview-'))throw new DOMException('Storage full','QuotaExceededError');
      write.call(this,key,value);
    };
  });
  await other.reload();
  const fallback=await open(other,0.5);
  await fallback.evaluate((video:HTMLVideoElement)=>{video.volume=0.4;video.muted=true;});
  await close(other);
  await open(other,0.4,'曲库歌曲',true);
});

for(const close of ['Escape','button','backdrop'])test(`preview restores focus after ${close} dismissal`,async({page})=>{
  await libraryFixture(page);
  await page.route('**/api/library/preview',route=>route.fulfill({json:{url:'/media/preview?focus'}}));
  await page.route('**/media/preview?**',route=>route.fulfill({status:502,body:'fixture'}));
  await page.goto('/#/library');
  for(const view of ['按歌曲','按资源']){
    await page.getByRole('tab',{name:view}).click();
    const trigger=page.getByRole('table',{name:view==='按歌曲'?'曲库歌曲':'曲库资源'}).getByRole('button',{name:'预览',exact:true}).last();
    await trigger.focus();await page.keyboard.press('Enter');
    const player=page.getByLabel('曲库预览播放器');
    await expect(player).toHaveAttribute('src','/media/preview?focus');
    const old=await player.elementHandle();
    if(close==='Escape')await page.keyboard.press('Escape');
    else if(close==='button')await page.getByRole('button',{name:'关闭预览',exact:true}).click();
    else {
      await page.mouse.move(5,5);
      await page.mouse.down();
      // The dialog still owns focus while the backdrop is held down.
      await expect(page.locator('[role="dialog"]:focus-within')).toHaveCount(1);
      await page.mouse.up();
    }
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(trigger).toBeFocused();
    expect(await old!.evaluate(v=>v.getAttribute('src'))).toBeNull();
  }
});

test('an abandoned preparation cannot replace a later preview',async({page})=>{
  await libraryFixture(page);
  let finishFirst!:()=>void,firstRequested=false;
  const first=new Promise<void>(resolve=>{finishFirst=resolve;});
  await page.route('**/api/library/preview',async route=>{
    const id=route.request().postDataJSON().songID;
    if(id==='1'){firstRequested=true;await first;}
    await route.fulfill({json:{url:'/media/preview?song='+id}});
  });
  const requested:string[]=[];
  await page.route('**/media/preview?**',async route=>{requested.push(route.request().url());await route.fulfill({status:502,body:'unavailable'});});
  await page.goto('/#/library');
  const buttons=page.getByRole('table',{name:'曲库歌曲'}).getByRole('button',{name:'预览',exact:true});
  await buttons.first().click();await expect.poll(()=>firstRequested).toBe(true);
  await page.getByRole('button',{name:'关闭预览',exact:true}).click();
  await buttons.nth(1).click();
  await expect(page.getByLabel('曲库预览播放器')).toHaveAttribute('src','/media/preview?song=2');
  finishFirst();
  await expect.poll(()=>requested.length).toBeGreaterThan(0);
  expect(requested.every(url=>url.endsWith('song=2'))).toBe(true);
  await page.getByRole('button',{name:'关闭预览',exact:true}).click();
});

test('blocked or unknown songs do not prepare; preparation errors stay in preview',async({page})=>{
  const {songs}=await libraryFixture(page);
  songs[0].resource='';
  // The fixture only inferred normal; replace the whole response policy through its typed source.
  Object.assign(songs[1],{policy:'blocked'});
  await page.route('**/api/library/preview',route=>route.fulfill({status:400,json:{error:'当前资源没有可用地址，也无法通过歌曲获取此版本'}}));
  await page.goto('/#/library');
  const buttons=page.getByRole('table',{name:'曲库歌曲'}).getByRole('button',{name:'预览',exact:true});
  await expect(buttons.nth(0)).toBeDisabled();await expect(buttons.nth(1)).toBeDisabled();
  await buttons.nth(0).hover();
  await expect(page.getByRole('tooltip')).toHaveText('尚未识别视频资源。请先下载歌曲，或开启加速后在游戏中播放。');
  await buttons.nth(1).focus();
  await expect(page.getByRole('tooltip')).toHaveText('歌曲已屏蔽，请先解除屏蔽。');
  await page.keyboard.press('Enter');
  await page.keyboard.press('Space');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await buttons.nth(2).click();
  await expect(page.getByRole('dialog')).toContainText('当前资源没有可用地址，也无法通过歌曲获取此版本');
  await expect(page.getByLabel('曲库预览播放器')).not.toHaveAttribute('src');
});

const key='a'.repeat(32), missing='b'.repeat(32);

for(const width of [320,390])test(`long record details remain inside the viewport at ${width}px`,async({page},info)=>{
  const {songs}=await libraryFixture(page),template=songs[0];
  songs.splice(0,songs.length,...Array.from({length:50},(_,i)=>({...template,id:String(i+1),title:i===1?'长名称测试'.repeat(12):`交互测试歌曲 ${i+1}`,artist:i===1?'多人合作歌手'.repeat(12):'测试歌手'})));
  await page.setViewportSize({width,height:800});await page.goto('/#/library');
  const trigger=page.getByRole('button',{name:'歌曲 2 的详情',exact:true});
  await trigger.evaluate(el=>el.scrollIntoView({block:'center',inline:'end'}));
  await trigger.hover();
  const detail=page.getByRole('group',{name:'歌曲 2 的详情',exact:true});
  await expect(detail).toBeVisible();
  await detail.hover();await expect(detail).toBeVisible();
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  await trigger.focus();await page.keyboard.press('Enter');
  await expect(detail.getByRole('link')).toBeFocused();
  await expect.poll(async()=>{const box=(await detail.boundingBox())!;return box.x>=0&&box.x+box.width<=width&&box.y>=0&&box.y+box.height<=800;}).toBe(true);
  await expect(detail.getByRole('heading')).toBeInViewport();
  await expect(detail.getByRole('link')).toBeInViewport({ratio:1});
  await page.screenshot({path:info.outputPath('long-details.png'),animations:'disabled'});
  await page.keyboard.press('Escape');await expect(detail).toBeHidden();await expect(trigger).toBeFocused();
});

async function libraryFixture(page:Page,videoError?:string) {
  const api=await mockAPI(page,{libraryView:'list'}),queries:URLSearchParams[]=[];
  const local={...api.files[0],key,songs:[{id:'1',title:'共同视频一'},{id:'2',title:'共同视频二'}],songCount:2};
  const resources:Record<string,LibraryResource>={
    [key]:{key,size:12345,duration:null,songs:local.songs,songCount:2,local},
    [missing]:{key:missing,size:null,duration:null,songs:[{id:'3',title:'缺失视频'}],songCount:1,local:null},
  };
  const songs=[1,2,3].map(id=>({id:String(id),title:id<3?'共同视频'+id:'缺失视频',artist:'歌手资料',dancer:'舞者资料',group:'社团资料',score:123.456,hasDemand:true,policy:'normal' as const,resource:id<3?key:missing}));
  await page.route('**/api/library?**',async route=>{
    const p=new URL(route.request().url()).searchParams;queries.push(p);
    const text=p.get('q')||'';
    const chosen=songs.filter(s=>text.startsWith('id:')?s.id===text.slice(3):text.startsWith('md5:')?s.resource===text.slice(4):s.title.includes(text));
    const keys=Object.keys(resources).filter(k=>text.startsWith('md5:')?k===text.slice(4):!text||chosen.some(s=>s.resource===k));
    const offset=Number(p.get('offset')||0);
    const byResource=p.get('view')==='resources';
    const data:LibraryPage={videoError,storageID:'fixture',databaseID:'fixture-db',songs:byResource?[]:chosen.slice(offset,offset+50),keys:byResource?keys.slice(offset,offset+50):[],resources,total:byResource?keys.length:chosen.length,fileCount:1,totalBytes:12345};
    await route.fulfill({json:data});
  });
  if(videoError)for(const resource of Object.values(resources))resource.local=null;
  return {...api,resources,songs,queries};
}

async function holdLibraryView(page:Page,view:'songs'|'resources'){
  const requested=Promise.withResolvers<void>(),gate=Promise.withResolvers<void>();
  // A deletion can refresh the destination again before the first request completes.
  await page.route(url=>url.pathname==='/api/library'&&url.searchParams.get('view')===view,async route=>{
    requested.resolve();
    await gate.promise;
    await route.fallback();
  });
  return {requested:requested.promise,release:gate.resolve};
}

test('library tabs keep populated results and their sort until the selected view arrives',async({page})=>{
  await libraryFixture(page);
  await page.goto('/#/library?view=songs&sort=title&direction=ascending');
  const panel=page.locator('#library-results');
  const rows=panel.locator('tbody tr');
  await expect(rows).toHaveCount(3);
  const title=page.getByRole('button',{name:'按名称排序',exact:true}).locator('..');
  await expect(title).toHaveAttribute('aria-sort','ascending');
  for(const [name,view,before,after] of [['按资源','resources',3,2],['按歌曲','songs',2,3]] as const){
    const gate=await holdLibraryView(page,view);
    try{
      const tab=page.getByRole('tab',{name});
      await Promise.all([gate.requested,tab.click()]);
      await expect(tab).toHaveAttribute('aria-selected','true');
      expect(await rows.count()).toBe(before);
      if(view==='resources')expect(await panel.locator('.song-table [aria-sort="ascending"]').count()).toBe(1);
    }finally{gate.release();}
    await expect(rows).toHaveCount(after);
  }
});

test('deletion failure receives focus while the next library view is pending',async({page})=>{
  await libraryFixture(page);
  const deletion=Promise.withResolvers<void>();
  await page.route('**/api/cache/delete',async route=>{
    await deletion.promise;
    await route.fulfill({json:[{key,result:'failed'}]});
  });
  await page.goto('/#/library?view=resources');
  await page.getByRole('button',{name:'删除本地视频',exact:true}).click();
  await Promise.all([page.waitForRequest('**/api/cache/delete'),page.getByRole('dialog').getByRole('button',{name:'确认删除'}).click()]);
  const gate=await holdLibraryView(page,'songs');
  const result=page.getByRole('region',{name:'文件操作结果'});
  try{
    await Promise.all([gate.requested,page.getByRole('tab',{name:'按歌曲'}).click()]);
    deletion.resolve();
    await expect(result).toBeFocused();
    await expect(result).toContainText('删除失败');
    await expect(page.locator('#library-results')).toHaveAttribute('inert','');
  }finally{deletion.resolve();gate.release();}
  await expect(page.getByRole('table',{name:'曲库歌曲'})).toBeVisible();
  await expect(result).toBeFocused();
});

test('song and resource views share state and deletion impact; targets use existing batch',async({page})=>{
  const {calls}=await libraryFixture(page);
  await page.goto('/#/library');
  const songs=page.getByRole('table',{name:'曲库歌曲'});
  await expect(songs.getByText('已保存',{exact:true})).toHaveCount(2);
  await expect(songs.getByRole('columnheader')).toHaveText(['ID','名称','歌手','舞者','需求分','偏好','本地状态','操作']);
  await expect(songs.getByRole('row').nth(1).getByRole('cell')).toHaveText(['1','共同视频1','歌手资料','舞者资料','12,350','','已保存','详情']);
  await songs.getByRole('button',{name:'删除本地视频'}).first().click();
  await expect(page.getByRole('dialog')).toContainText('影响 2 首已知关联歌曲');
  await expect(page.getByRole('dialog')).toContainText('共同视频一');
  await expect(page.getByRole('dialog')).toContainText('共同视频二');
  await page.getByRole('button',{name:'取消',exact:true}).click();
  expect(calls.some(c=>c.path==='cache/delete')).toBe(false);
  await songs.getByRole('button',{name:'下载歌曲',exact:true}).last().click();
  await expect.poll(()=>calls.find(c=>c.path==='batch/download')?.body).toEqual({storageID:'fixture',songID:'3'});
  await page.getByRole('tab',{name:'按资源'}).click();
  const list=page.getByRole('table',{name:'曲库资源'});
  await expect(list.getByText('已保存',{exact:true})).toHaveCount(1);
  await expect(list.getByText('时长未知')).toHaveCount(0);
  await expect(list.locator('tbody tr').first().getByRole('cell').nth(2)).toHaveText('12,345 B');
  await list.getByRole('button',{name:'下载资源',exact:true}).last().click();
  await expect.poll(()=>calls.filter(c=>c.path==='batch/download').at(-1)?.body).toEqual({storageID:'fixture',resource:missing});
});

for(const theme of ['light','dark'] as const)test(`demand scores use a hundred-point display and distinguish their source in ${theme}`,async({page},info)=>{
  const {songs}=await libraryFixture(page);
  const cases=[
    {score:0.123456,hasDemand:true,text:'12.35'},
    {score:1,hasDemand:true,text:'100.0'},
    {score:1.23456,hasDemand:true,text:'123.5'},
    {score:12.3456,hasDemand:true,text:'1,235'},
    {score:0,hasDemand:true,text:'0.00'},
    {score:0.5,hasDemand:false,text:'50.00'},
    {score:0.012345,hasDemand:false,text:'1.23'},
    {score:0.0000123,hasDemand:false,text:'0.00'},
  ];
  const template=songs[0];
  songs.splice(0,songs.length,...cases.map((c,i)=>({...template,...c,id:String(i+1),title:`分数示例 ${i+1}`})));
  await page.emulateMedia({colorScheme:theme});await page.setViewportSize({width:1280,height:900});
  await page.goto('/#/library');
  const table=page.getByRole('table',{name:'曲库歌曲'}),rows=table.getByRole('row');
  await expect(rows).toHaveCount(cases.length+1);
  for(const [i,c] of cases.entries()) {
    const cell=rows.nth(i+1).getByRole('cell').nth(4);
    await expect(cell).toHaveText(c.text);
    await expect(cell).toHaveAccessibleName(`${c.hasDemand?'真实分数':'初始分数'} ${c.text}`);
    const colors=await cell.locator('span').evaluate((el,real)=>{
      const style=getComputedStyle(el),probe=document.createElement('span');
      probe.style.color=`var(--colorNeutralForeground${real?'1':'3'})`;el.append(probe);
      const wanted=getComputedStyle(probe).color;probe.remove();return {actual:style.color,wanted};
    },c.hasDemand);
    expect(colors.actual).toBe(colors.wanted);
  }
  const color=(i:number)=>rows.nth(i).getByRole('cell').nth(4).locator('span').evaluate(el=>getComputedStyle(el).color);
  expect(await color(1)).not.toBe(await color(6));
  await table.getByRole('button',{name:'歌曲 6 的详情',exact:true}).focus();await page.keyboard.press('Enter');
  await expect(page.getByText('分数来源',{exact:true})).toBeVisible();
  await expect(page.getByText('初始分数',{exact:true})).toBeVisible();
  await page.keyboard.press('Escape');
  await page.screenshot({path:info.outputPath('demand-scores.png'),fullPage:true});
});

test('library pagination stays bounded and applies the submitted search',async({page})=>{
  const {songs,queries}=await libraryFixture(page);
  for(let id=4;id<=121;id++)songs.push({...songs[2],id:String(id),title:'额外歌曲 '+id});
  await page.goto('/#/library');
  const list=page.getByRole('table',{name:'曲库歌曲'});
  const count=page.locator('.library-result-count');
  await expect(list.getByRole('row')).toHaveCount(51);
  await expect(count).toHaveText('共 121 首歌曲');
  await page.getByRole('button',{name:'下一页曲库'}).click();
  await expect(page.getByText('第2/3页 · 共 121 首歌曲',{exact:true})).toBeVisible();
  await expect(count).toHaveText('共 121 首歌曲');
  await expect(list.getByRole('row')).toHaveCount(51);
  await page.getByRole('button',{name:'下一页曲库'}).click();
  await expect(list.getByRole('row')).toHaveCount(22);
  const pager=page.getByRole('navigation',{name:'曲库分页',exact:true});
  await expect(pager).toContainText('第3/3页 · 共 121 首歌曲');
  await expect(page.getByRole('button',{name:'下一页曲库',exact:true})).toBeDisabled();
  await page.getByLabel('搜索曲库').fill('额外歌曲 121');
  await expect(count).toHaveText('共 121 首歌曲');
  await page.getByRole('button',{name:'查找',exact:true}).click();
  await expect(list.getByRole('row')).toHaveCount(2);
  await expect(pager).toContainText('第1/1页 · 共 1 首歌曲');
  await expect(count).toHaveText('共 1 首歌曲');
  expect(queries.at(-1)?.get('q')).toBe('额外歌曲 121');
  expect(queries.at(-1)?.get('offset')).toBe('0');
  await page.getByLabel('搜索曲库').fill('没有这首歌曲');
  await page.getByRole('button',{name:'查找',exact:true}).click();
  await expect(pager.getByRole('status')).toHaveText('共 0 首歌曲');
  await expect(count).toHaveText('共 0 首歌曲');
});

test('protected files stay saved while preference toggles switch, clear and retain state on failure',async({page})=>{
  const {resources,calls,songs:entries}=await libraryFixture(page);resources[key].local!.protected=true;
  const policies:SongPolicy[]=[];
  let fail=false;
  await page.route('**/api/songs',async route=>{
    const body=route.request().postDataJSON();policies.push(body.policy);
    expect(body.storageID).toBe('fixture-db');expect(body.id).toBe('1');
    if(fail)return route.fulfill({status:400,body:'偏好保存失败。'});
    Object.assign(entries[0],{policy:body.policy});
    await route.fulfill({json:{ok:true}});
  });
  await page.goto('/#/library');
  const songs=page.getByRole('table',{name:'曲库歌曲'});
  await expect(songs.getByText('受保护')).toHaveCount(2);
  await expect(songs.getByText('已保存',{exact:true})).toHaveCount(0);
  await expect(songs.getByRole('button',{name:'删除本地视频'}).first()).toBeDisabled();
  const preferences=page.getByRole('group',{name:'歌曲 1 的偏好',exact:true});
  const favorite=preferences.getByRole('button',{name:'收藏',exact:true}),blocked=preferences.getByRole('button',{name:'屏蔽',exact:true});
  const check=async(policy:SongPolicy)=>{
    await expect(favorite).toHaveAttribute('aria-pressed',String(policy==='favorite'));
    await expect(blocked).toHaveAttribute('aria-pressed',String(policy==='blocked'));
    await expect(favorite).toBeEnabled();await expect(blocked).toBeEnabled();
  };
  await check('normal');
  await favorite.focus();await favorite.press('Enter');await check('favorite');await expect(favorite).toBeFocused();
  await expect(page.getByRole('tooltip')).toHaveText('取消收藏');
  await page.keyboard.press('Escape');
  await blocked.press('Space');await check('blocked');await expect(blocked).toBeFocused();
  await expect(songs.getByRole('button',{name:'预览',exact:true}).first()).toBeDisabled();
  await favorite.click();await check('favorite');
  await favorite.click();await check('normal');
  await blocked.click();await check('blocked');
  await blocked.click();await check('normal');
  fail=true;await favorite.click();
  await expect(page.getByRole('listitem',{name:'偏好保存失败。',exact:true})).toBeVisible();
  await check('normal');
  expect(policies).toEqual(['favorite','blocked','favorite','normal','blocked','normal','favorite']);
  await expect(songs.getByText('受保护',{exact:true})).toHaveCount(2);
  await expect(songs.getByText('已保存',{exact:true})).toHaveCount(0);
  expect(calls.some(c=>c.path==='batch/download'||c.path==='batch/start')).toBe(false);
});

test('unavailable videos leave song preferences usable and availability unknown',async({page})=>{
  const {calls}=await libraryFixture(page,'测试视频盘已断开');
  await page.goto('/#/library');
  await expect(page.getByRole('group').filter({hasText:'视频目录不可用，本地视频状态未知。'})).toBeVisible();
  const songs=page.getByRole('table',{name:'曲库歌曲'});
  await expect(songs.getByText('未知',{exact:true})).toHaveCount(3);
  await expect(songs.getByText('未保存',{exact:true})).toHaveCount(0);
  await expect(page.getByRole('region',{name:'曲库概览'}).getByText('—',{exact:true})).toHaveCount(2);
  await expect(songs.getByRole('button',{name:'下载歌曲',exact:true}).first()).toBeDisabled();
  await page.getByRole('group',{name:'歌曲 1 的偏好',exact:true}).getByRole('button',{name:'收藏',exact:true}).click();
  await expect.poll(()=>calls.find(c=>c.path==='songs')?.body).toEqual({storageID:'fixture-db',id:'1',policy:'favorite'});
  expect(calls.some(c=>c.path==='cache/delete'||c.path==='batch/download')).toBe(false);
});

test('historical object links retain exact identity and explain missing objects',async({page})=>{
  const {queries}=await libraryFixture(page);
  await page.route('**/api/history?**',route=>route.fulfill({json:{storageID:'fixture',requests:[{id:1,at:Date.now(),completedAt:Date.now(),songID:'999',resource:'c'.repeat(32),method:'GET',elapsedMS:5,bytes:5,responseBytes:5,status:200,outcome:'completed'}],total:1,hasMore:false,nextCursor:''}}));
  await page.goto('/#/timeline');
  await page.getByRole('link',{name:'ID 999',exact:true}).click();
  await expect(page.getByText('没有匹配项，请调整搜索或更新清单。')).toBeVisible();
  expect(queries.at(-1)?.get('q')).toBe('id:999');
  await page.goBack();
  await page.getByRole('link',{name:'c'.repeat(12)+'…',exact:true}).click();
  await expect(page.getByRole('tab',{name:'按资源'})).toHaveAttribute('aria-selected','true');
  await expect(page.getByText('没有匹配项，请调整搜索或更新清单。')).toBeVisible();
  expect(queries.at(-1)?.get('q')).toBe('md5:'+'c'.repeat(32));
});

test('object links become editable searches across both views and browser history',async({page})=>{
  const {queries}=await libraryFixture(page);
  await page.goto('/#/library?resource='+key);
  const search=page.getByRole('searchbox',{name:'搜索曲库',exact:true});
  await expect(search).toHaveValue('md5:'+key);
  await expect(page).toHaveURL(/#\/library\?view=resources&q=md5%3A/);
  await expect(page.getByRole('link',{name:'返回完整曲库',exact:true})).toHaveCount(0);
  await page.getByRole('tab',{name:'按歌曲',exact:true}).click();
  await expect(page.getByRole('table',{name:'曲库歌曲'}).locator('tbody tr')).toHaveCount(2);
  await expect(search).toHaveValue('md5:'+key);
  await page.goBack();await expect(page.getByRole('tab',{name:'按资源',exact:true})).toHaveAttribute('aria-selected','true');
  await page.getByRole('table',{name:'曲库资源'}).getByRole('link',{name:'共同视频一',exact:true}).click();
  await expect(search).toHaveValue('id:1');
  await expect(page.getByRole('table',{name:'曲库歌曲'}).locator('tbody tr')).toHaveCount(1);
  await page.reload();await expect(search).toHaveValue('id:1');
  await page.getByRole('tab',{name:'按资源',exact:true}).click();
  await expect(page.getByRole('table',{name:'曲库资源'}).locator('tbody tr')).toHaveCount(1);
  await search.fill('缺失视频');await search.press('Enter');
  await expect(page.getByRole('table',{name:'曲库资源'})).toContainText(missing);
  await page.goBack();await expect(search).toHaveValue('id:1');
  await page.goForward();await expect(search).toHaveValue('缺失视频');
  await search.fill('');await search.press('Enter');
  await expect(page.getByRole('table',{name:'曲库资源'}).locator('tbody tr')).toHaveCount(2);
  expect(queries.every(q=>!q.has('song')&&!q.has('resource'))).toBe(true);
});

for(const view of ['songs','resources'] as const)test(`rejected ${view} query retains the successful second-page summary`,async({page})=>{
  const {songs,resources}=await libraryFixture(page);
  if(view==='songs')for(let id=4;id<=60;id++)songs.push({...songs[2],id:String(id),title:'额外歌曲 '+id});
  else for(let id=3;id<=60;id++){
    const key=id.toString(16).padStart(32,'0');
    resources[key]={key,size:null,duration:null,songs:[],songCount:0,local:null};
  }
  await page.route('**/api/library?**',async route=>{
    if(new URL(route.request().url()).searchParams.get('q')==='id:0')await route.fulfill({status:400,json:{error:'id: 后请输入正整数歌曲 ID，例如 id:2367',code:'invalid_library_search'}});
    else await route.fallback();
  });
  await page.goto('/#/library?view='+view);
  const table=page.getByRole('table',{name:view==='songs'?'曲库歌曲':'曲库资源'}),pager=page.getByRole('navigation',{name:'曲库分页'}),search=page.getByRole('searchbox',{name:'搜索曲库',exact:true});
  await page.getByRole('button',{name:'下一页曲库',exact:true}).click();
  await expect(pager).toContainText('第2/');await expect(table.locator('tbody tr')).toHaveCount(10);
  const rows=await table.locator('tbody').innerText(),summary=await pager.getByRole('status').innerText();
  const count=page.locator('.library-result-count'),countText=await count.innerText();
  expect(countText).toBe(`共 60 ${view==='songs'?'首歌曲':'个资源'}`);
  await search.fill('id:0');await search.press('Enter');
  await expect(search).toHaveAttribute('aria-invalid','true');
  expect(await table.locator('tbody').innerText()).toBe(rows);
  await expect(pager.getByRole('status')).toHaveText(summary);
  await expect(count).toHaveText(countText);
  await expect(page.getByRole('button',{name:'上一页曲库',exact:true})).toBeDisabled();
  await expect(page.getByRole('button',{name:'下一页曲库',exact:true})).toBeDisabled();
  await search.fill('');await search.press('Enter');
  await expect(search).not.toHaveAttribute('aria-invalid','true');
  await expect(table.locator('tbody tr')).toHaveCount(50);await expect(pager).toContainText('第1/');
});

for(const width of [320,390,1280])test(`invalid field searches keep the layout stable at ${width}px`,async({page},info)=>{
  await libraryFixture(page);
  await page.route('**/api/library?**',async route=>{
    const q=new URL(route.request().url()).searchParams.get('q');
    if(q==='id:0'||q==='md5:abc')await route.fulfill({status:400,json:{error:q==='id:0'?'id: 后请输入正整数歌曲 ID，例如 id:2367':'md5: 后请输入完整的 32 位资源标识',code:'invalid_library_search'}});
    else await route.fallback();
  });
  await page.setViewportSize({width,height:844});await page.goto('/#/library');
  const search=page.getByRole('searchbox',{name:'搜索曲库',exact:true});
  const searchBox=page.locator('.library-search-box'),clear=page.getByRole('button',{name:'清空搜索',exact:true});
  const table=page.getByRole('table',{name:'曲库歌曲'});
  const stable=[page.getByRole('combobox',{name:'筛选',exact:true}),page.getByRole('button',{name:'查找',exact:true}),page.getByRole('tablist',{name:'曲库视图',exact:true}),table,page.getByRole('navigation',{name:'曲库分页'}),searchBox,clear];
  await expect(table.locator('tbody tr')).toHaveCount(3);
  await page.evaluate(()=>window.scrollTo(0,0));
  const positions=async()=>Promise.all(stable.map(target=>target.evaluate(el=>{const box=el.getBoundingClientRect();return {x:box.x+scrollX,y:box.y+scrollY,width:box.width,height:box.height};})));
  const before=await positions();
  await expect(page.locator('.library-search-error')).toHaveCount(0);
  const fullInput=await search.boundingBox(),clearBox=await clear.boundingBox();
  expect(fullInput!.x+fullInput!.width).toBeCloseTo(clearBox!.x,0);
  await search.fill('id:0');await search.press('Enter');
  await expect(search).toHaveAttribute('aria-invalid','true');await expect(search).toHaveAccessibleDescription(/正整数歌曲 ID/);
  await expect(page.getByRole('button',{name:'查找',exact:true})).toBeEnabled();
  await expect(page.getByText('检查失败',{exact:true})).toHaveCount(0);
  await expect(page.getByRole('group',{name:'本地视频',exact:true})).toContainText('1 个');
  expect(await positions()).toEqual(before);
  const error=page.getByRole('button',{name:'搜索曲库：错误',exact:true});
  const box=await searchBox.boundingBox(),icon=await error.boundingBox(),dismiss=await clear.boundingBox();
  expect((await search.boundingBox())!.width).toBeLessThan(fullInput!.width);
  expect(icon!.x).toBeGreaterThanOrEqual(box!.x);expect(icon!.y).toBeGreaterThanOrEqual(box!.y);
  expect(icon!.x+icon!.width).toBeLessThanOrEqual(dismiss!.x);expect(dismiss!.x+dismiss!.width).toBeLessThanOrEqual(box!.x+box!.width);
  expect(icon!.y+icon!.height).toBeLessThanOrEqual(box!.y+box!.height);
  await error.hover();await expect(page.getByRole('tooltip')).toContainText('正整数歌曲 ID');
  expect(await positions()).toEqual(before);
  await page.keyboard.press('Escape');await page.mouse.move(0,0);await error.focus();
  await expect(page.getByRole('tooltip')).toContainText('正整数歌曲 ID');
  await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
  await search.fill('md5:abc');await search.press('Enter');
  await expect(search).toHaveAccessibleDescription(/32 位资源标识/);
  expect(await positions()).toEqual(before);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('invalid-query-mobile.png'),fullPage:false});
  await clear.click();await expect(search).toHaveValue('');await expect(search).toBeFocused();
  expect(await positions()).toEqual(before);
  await search.press('Enter');
  await expect(search).not.toHaveAttribute('aria-invalid','true');
  await expect(error).toHaveCount(0);
  await expect(page.locator('.library-search-error')).toHaveCount(0);
  expect((await search.boundingBox())!.width).toBe(fullInput!.width);
  await searchBox.screenshot({path:info.outputPath('normal-search.png')});
  await expect(page.getByRole('table',{name:'曲库歌曲'}).locator('tbody tr')).toHaveCount(3);
  expect(await positions()).toEqual(before);
});

test('query URL restores sorting, filters and pagination without moving tab focus',async({page})=>{
  const {songs,queries}=await libraryFixture(page);
  for(let id=4;id<=60;id++)songs.push({...songs[2],id:String(id),title:'额外歌曲 '+id});
  await page.goto('/#/library');
  const search=page.getByRole('searchbox',{name:'搜索曲库',exact:true}),filter=page.getByRole('combobox',{name:'筛选',exact:true});
  await search.fill('额外歌曲');await filter.selectOption('missing');await search.press('Enter');
  await search.fill('尚未提交的搜索');
  const header=page.getByRole('button',{name:'按名称排序',exact:true});await header.click();
  await expect(header).toBeFocused();
  await expect(search).toHaveValue('尚未提交的搜索');
  await page.getByRole('button',{name:'下一页曲库',exact:true}).click();
  await expect(search).toHaveValue('尚未提交的搜索');
  await expect(page.getByRole('navigation',{name:'曲库分页'})).toContainText('第2/');
  const url=page.url();await page.reload();
  await expect(search).toHaveValue('额外歌曲');await expect(filter).toHaveValue('missing');
  await expect(page.getByRole('navigation',{name:'曲库分页'})).toContainText('第2/');
  await expect(header.locator('..')).toHaveAttribute('aria-sort','ascending');
  await page.getByRole('tab',{name:'按资源',exact:true}).click();
  await expect(page.getByRole('tab',{name:'按资源',exact:true})).toBeFocused();
  await expect(search).toHaveValue('额外歌曲');await expect(filter).toHaveValue('');
  expect(queries.at(-1)?.get('offset')).toBe('0');expect(queries.at(-1)?.get('sort')).toBe('score');
  await page.goBack();await expect(page).toHaveURL(url);
  await expect(page.getByRole('navigation',{name:'曲库分页'})).toContainText('第2/');
  await expect(filter).toHaveValue('missing');
  await search.focus();await expect(search).toHaveAccessibleDescription('');
  await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
});

for(const width of [320,390,1280])test(`library layout at ${width}px`,async({page},info)=>{
  const {songs,resources:resourceData}=await libraryFixture(page);
  songs[0].title='很长的歌曲名称'.repeat(20);songs[0].artist='很长的歌手名称'.repeat(20);songs[0].dancer='很长的舞者名称'.repeat(20);
  resourceData[key].songs[0].title=songs[0].title;
  Object.assign(songs[1],{policy:'favorite'});Object.assign(songs[2],{policy:'blocked'});
  await page.setViewportSize({width,height:900});await page.emulateMedia({colorScheme:width===390?'dark':'light',forcedColors:width===320?'active':'none'});
  await page.goto('/#/library');await expect(page.getByRole('table',{name:'曲库歌曲'})).toBeVisible();
  const count=page.locator('.library-result-count');
  await expect(count).toHaveText('共 3 首歌曲');
  const countBox=(await count.boundingBox())!,searchLabel=(await page.getByText('搜索曲库',{exact:true}).boundingBox())!;
  expect(countBox.x+countBox.width).toBeLessThanOrEqual(searchLabel.x);
  expect(Math.abs(countBox.y+countBox.height/2-searchLabel.y-searchLabel.height/2)).toBeLessThanOrEqual(1);
  const checkProtection=async(table:Locator,view:string)=>{
    const column=table.getByRole('columnheader',{name:'本地状态',exact:true});
    const before=(await column.boundingBox())!;
    resourceData[key].local!.protected=true;
    await page.getByRole('button',{name:'查找',exact:true}).click();
    const badge=table.getByText('受保护',{exact:true}).first();
    await expect(badge).toBeVisible();await expect(table.getByText('已保存',{exact:true})).toHaveCount(0);
    expect(Math.abs((await column.boundingBox())!.width-before.width)).toBeLessThan(1);
    await expect(table.getByRole('button',{name:'删除本地视频'}).first()).toBeDisabled();
    await badge.focus();await expect(page.getByRole('tooltip')).toHaveText('正在使用、校验或准备播放，暂不能删除。');
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
    await page.screenshot({path:info.outputPath(`protected-${view}.png`),animations:'disabled'});
    resourceData[key].local!.protected=false;
    await page.getByRole('button',{name:'查找',exact:true}).click();
    await expect(table.getByText('受保护',{exact:true})).toHaveCount(0);
    await expect(table.getByText('已保存',{exact:true}).first()).toBeVisible();
    expect(Math.abs((await column.boundingBox())!.width-before.width)).toBeLessThan(1);
  };
  await checkProtection(page.getByRole('table',{name:'曲库歌曲'}),'songs');
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('library-songs.png'),fullPage:true,animations:'disabled'});
  const cells=page.getByRole('table',{name:'曲库歌曲'}).locator('tbody tr').first().getByRole('cell');
  const rem=await page.evaluate(()=>parseFloat(getComputedStyle(document.documentElement).fontSize));
  expect((await cells.nth(2).boundingBox())!.width).toBeGreaterThanOrEqual(6*rem);
  expect((await cells.nth(3).boundingBox())!.width).toBeGreaterThanOrEqual(6*rem);
  const fullText=async(cell:Locator,text:string,name:string,target=cell.locator('.fui-TableCellLayout'),truncated=false)=>{
    const main=cell.locator('.fui-TableCellLayout__main');
    expect(await main.evaluate(el=>el.scrollWidth>el.clientWidth)).toBe(truncated);
    expect(await main.evaluate(el=>el.scrollHeight<=el.clientHeight)).toBe(true);
    await target.hover();
    const tooltip=page.getByRole('tooltip');await expect(tooltip).toHaveText(text);
    const bounds=(await tooltip.boundingBox())!;
    expect(bounds.x).toBeGreaterThanOrEqual(0);expect(bounds.x+bounds.width).toBeLessThanOrEqual(width);
    await page.screenshot({path:info.outputPath(`full-text-${name}.png`),animations:'disabled'});
    await page.keyboard.press('Escape');await expect(tooltip).toHaveCount(0);
    await page.mouse.move(0,0);await target.focus();await expect(tooltip).toHaveText(text);
    await expect(target).toHaveAccessibleName(text);
    await page.keyboard.press('Escape');await expect(tooltip).toHaveCount(0);
  };
  await fullText(cells.nth(1),songs[0].title,'title');
  await fullText(cells.nth(2),songs[0].artist,'artist');
  await fullText(cells.nth(3),songs[0].dancer,'dancer');
  const blocked=page.getByRole('group',{name:'歌曲 3 的偏好',exact:true}).getByRole('button',{name:'屏蔽',exact:true});
  await blocked.focus();await expect(blocked).toBeInViewport();await expect(blocked).toHaveAttribute('aria-pressed','true');
  await page.keyboard.press('Escape');
  await page.screenshot({path:info.outputPath('library-actions.png'),fullPage:true,animations:'disabled'});
  await page.getByRole('tab',{name:'按资源'}).click();
  const resources=page.getByRole('table',{name:'曲库资源'});
  await expect(resources.getByRole('columnheader',{name:'关联歌曲',exact:true})).toBeVisible();
  await checkProtection(resources,'resources');
  const resourceCell=resources.locator('tbody tr').first().getByRole('cell').first(),md5=resourceCell.getByText(key,{exact:true});
  await expect(md5).toHaveCSS('font-family',/Consolas|monospace/);
  expect(await md5.evaluate(el=>el.scrollWidth<=el.clientWidth)).toBe(true);
  const cellWidth=(await resourceCell.boundingBox())!.width;
  expect(cellWidth-(await md5.boundingBox())!.width).toBeLessThanOrEqual(20);
  if(width===1280){
    const widths=()=>resources.locator('tbody tr').first().getByRole('cell').evaluateAll(cells=>cells.map(cell=>cell.getBoundingClientRect().width));
    const before=await widths();await page.setViewportSize({width:1480,height:900});const after=await widths();
    for(const index of [0,2,3,4])expect(Math.abs(after[index]-before[index])).toBeLessThan(1);
    expect(after[1]-before[1]).toBeGreaterThan(190);
    await page.setViewportSize({width,height:900});
  }
  expect((await resources.getByRole('button',{name:`资源 ${key} 的详情`,exact:true}).boundingBox())!.width).toBeLessThan(48);
  const related=resourceData[key].songs.map(song=>song.title).join(' / ');
  await expect(resources.locator('tbody tr').first().getByRole('cell').nth(1)).toContainText(related);
  const relatedCell=resources.locator('tbody tr').first().getByRole('cell').nth(1);
  await fullText(relatedCell,songs[0].title,'related',relatedCell.getByRole('link').first(),true);
  await resources.getByRole('button',{name:`资源 ${key} 的详情`,exact:true}).hover();
  await expect(page.getByRole('group',{name:`资源 ${key} 的详情`,exact:true})).toBeVisible();
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('library.png'),fullPage:true});
});


test('idle library preserves deletion confirmations without polling',async({page})=>{
  const {resources,calls,queries}=await libraryFixture(page);
  await page.clock.install();
  await page.goto('/#/library');
  const resourceResponse=page.waitForResponse(response=>{
    const url=new URL(response.url());
    return url.pathname==='/api/library'&&url.searchParams.get('view')==='resources';
  });
  await page.getByRole('tab',{name:'按资源'}).click();
  await resourceResponse;
  await expect(page.getByRole('table',{name:'曲库资源'})).toHaveAttribute('aria-busy','false');
  let count=queries.length;
  resources[key].local!.lastRequest=Date.now();
  await page.clock.fastForward(11000);
  expect(queries).toHaveLength(count);
  await page.getByRole('button',{name:'删除本地视频',exact:true}).click();
  await expect(page.getByRole('dialog')).toContainText('影响 2 首已知关联歌曲');
  count=queries.length;
  await page.clock.fastForward(11000);
  expect(queries).toHaveLength(count);
  await page.getByRole('button',{name:'确认删除',exact:true}).click();
  await expect.poll(()=>calls.find(c=>c.path==='cache/delete')?.body).toEqual({storageID:'fixture',entries:[{key,stamp:resources[key].local!.stamp}]});
});

for(const change of ['stamp','protected','missing','title'] as const)test('deletion confirmation rejects refreshed '+change,async({page})=>{
  const {resources,calls,queries,state}=await libraryFixture(page);
  state.import.running=true;
  await page.clock.install();
  await page.goto('/#/library');
  await page.getByRole('tab',{name:'按资源'}).click();
  await page.getByRole('button',{name:'删除本地视频',exact:true}).click();
  await expect(page.getByRole('dialog')).toBeVisible();
  if(change==='stamp')resources[key].local!.stamp='replacement-file';
  if(change==='protected')resources[key].local!.protected=true;
  if(change==='missing')resources[key].local=null;
  if(change==='title')resources[key].local!.songs[0].title='更新后的歌曲';
  const count=queries.length;
  state.import.running=false;
  await page.clock.fastForward(5100);
  await expect.poll(()=>queries.length).toBeGreaterThan(count);
  await page.getByRole('button',{name:'确认删除',exact:true}).click();
  await expect(page.getByRole('region',{name:'文件操作结果',exact:true})).toBeFocused();
  await expect(page.getByText('文件或歌曲关联已变化，请刷新后重新选择并确认。',{exact:true})).toBeVisible();
  expect(calls.some(c=>c.path==='cache/delete')).toBe(false);
  if(change==='missing')await expect(page.getByRole('button',{name:'删除本地视频',exact:true})).toHaveCount(0);
  if(change==='protected')await expect(page.getByRole('button',{name:'删除本地视频',exact:true})).toBeDisabled();
});

test('compact rows, tooltip and operation feedback keep the table in place',async({page})=>{
  const {songs}=await libraryFixture(page);
  for(let id=4;id<=12;id++)songs.push({...songs[2],id:String(id),title:'额外歌曲 '+id});
  await page.setViewportSize({width:1440,height:1000});
  await page.goto('/#/library');
  const table=page.getByRole('table',{name:'曲库歌曲'}),rows=table.getByRole('row');
  await expect(rows).toHaveCount(13);
  const before=await table.boundingBox();
  expect((await rows.nth(1).boundingBox())!.height).toBeLessThanOrEqual(72);
  for(const [target,description] of [[table.getByRole('button',{name:'按需求分排序',exact:true}),'反映歌曲需求程度。'],[table.getByRole('columnheader',{name:'偏好',exact:true}).getByText('偏好',{exact:true}),'屏蔽会拒绝新的播放和下载请求']] as const){
    await target.hover();await expect(page.getByRole('tooltip')).toContainText(description);
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
    await page.mouse.move(0,0);await target.focus();
    await expect(page.getByRole('tooltip')).toContainText(description);
    await expect(target).toHaveAccessibleDescription(new RegExp(description));
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
  }
  await expect(table.getByRole('button',{name:/需求分数说明|歌曲偏好说明/})).toHaveCount(0);
  await page.getByRole('group',{name:'歌曲 1 的偏好',exact:true}).getByRole('button',{name:'收藏',exact:true}).click();
  await expect(page.getByRole('listitem',{name:'歌曲 1 已设为收藏。',exact:true})).toBeVisible();
  expect((await table.boundingBox())!.y).toBe(before!.y);
  await page.getByRole('button',{name:'关闭通知'}).click();
  expect((await table.boundingBox())!.y).toBe(before!.y);
});

test('record details link navigates without leaving a blocking surface',async({page})=>{
  await libraryFixture(page);await page.goto('/#/library');
  await page.getByRole('button',{name:'歌曲 1 的详情',exact:true}).focus();await page.keyboard.press('Enter');
  await page.getByRole('link',{name:key,exact:true}).click();
  await expect(page.getByRole('table',{name:'曲库资源'})).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByRole('button',{name:'歌曲 1 的详情',exact:true})).toHaveCount(0);
});

test('import keeps its draft and uses a single confirmation dialog',async({page})=>{
  const {state}=await libraryFixture(page);state.settings.databasePath='C:\\New-Storage';
  await page.goto('/#/library');await page.getByRole('button',{name:'导入视频',exact:true}).click();
  await choosePath(page, '外部目录', 'C:\\Videos');
  await page.getByRole('button',{name:'下载视频',exact:true}).click();
  await page.getByRole('button',{name:'导入视频',exact:true}).click();
  await expect(page.getByRole('textbox',{name:'外部目录',exact:true})).toHaveValue('C:\\Videos');
  await page.getByRole('button',{name:'扫描并导入',exact:true}).click();
  await expect(page.getByRole('dialog')).toHaveCount(1);
  await expect(page.getByRole('dialog')).toContainText('新的数据位置尚未生效');
  await page.getByRole('button',{name:'取消',exact:true}).click();
  await expect(page.getByRole('textbox',{name:'外部目录',exact:true})).toBeVisible();
});

for(const width of [390,1280])for(const anchor of ['/library?view=resources','/library?view=songs','batch','vrcx-import','video-import'])test(`library anchor #${anchor} locates content and preserves the import draft at ${width}px`,async({page})=>{
  await libraryFixture(page);await page.setViewportSize({width,height:720});await page.goto('/#/library');
  await page.getByRole('button',{name:'导入视频',exact:true}).click();
  const draft=page.getByRole('textbox',{name:'外部目录',exact:true});await choosePath(page, '外部目录', 'C:\\Fixture-Videos');
  await page.evaluate(anchor=>{location.hash=anchor;},anchor);
  const target=page.locator(anchor.startsWith('/library')?'#library-browser':'#'+anchor);
  await expect(target).toBeVisible();await expect(target).toBeFocused();await expect(target).toBeInViewport();
  await expect(page.getByRole('table',{name:anchor==='/library?view=resources'?'曲库资源':'曲库歌曲',exact:true})).toBeVisible();
  await expect(draft).toBeVisible();
  await page.getByRole('button',{name:'导入视频',exact:true}).click();await expect(draft).toHaveValue('C:\\Fixture-Videos');
});

test('a failed refresh during deletion confirmation prevents acting on the retained snapshot',async({page})=>{
  const api=await mockAPI(page);api.state.import.running=true;await page.clock.install();await page.goto('/#/library?view=resources');
  await page.getByRole('table',{name:'曲库资源'}).locator('tbody tr').first().getByRole('button',{name:'删除本地视频',exact:true}).click();
  await page.route('**/api/library?*',route=>route.fulfill({status:503,json:{error:'offline'}}));
  api.state.import.running=false;
  await page.clock.fastForward(5100);await expect(page.getByText('曲库读取失败，请刷新重试。',{exact:true})).toBeVisible();
  await page.getByRole('dialog').getByRole('button',{name:'确认删除',exact:true}).click();
  await expect(page.getByRole('region',{name:'文件操作结果',exact:true})).toBeFocused();
  await expect(page.getByText('文件或歌曲关联已变化，请刷新后重新选择并确认。',{exact:true})).toBeVisible();
  expect(api.calls.some(c=>c.path==='cache/delete')).toBe(false);
});

for(const result of ['protected','missing','changed','failed'] as const)test('file deletion focuses a persistent '+result+' result',async({page},info)=>{
  const {resources}=await libraryFixture(page);
  if(result==='failed'){resources[key].local!.songs=[];resources[key].local!.songCount=0;}
  await page.route('**/api/cache/delete',async route=>{
    if(result==='missing')resources[key].local=null;
    await route.fulfill({json:[{key,result}]});
  });
  await page.clock.install();await page.goto('/#/library?view=resources');
  await page.getByRole('button',{name:'删除本地视频',exact:true}).click();
  await page.getByRole('dialog').getByRole('button',{name:'确认删除',exact:true}).click();
  const results=page.getByRole('region',{name:'文件操作结果',exact:true});
  await expect(results).toBeFocused();await expect(results).toBeInViewport();
  const summary=result==='protected'||result==='missing'?'已删除 0 个，跳过 1 个':'已删除 0 个，未删除 1 个';
  await expect(page.getByText(summary,{exact:true})).toHaveCount(1);
  await page.clock.fastForward(8100);await expect(results).toBeVisible();
  await expect(results.getByRole('row')).toHaveCount(2);
  await expect(results).toContainText({protected:'正在使用，暂不能删除',missing:'文件已不存在',changed:'文件或歌曲关联已变化',failed:'删除失败，请检查文件权限'}[result]);
  if(result==='failed')await expect(results).toContainText(key);
  await page.setViewportSize({width:390,height:900});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await results.screenshot({path:info.outputPath('file-results.png'),animations:'disabled'});
});

test('library tabs name their result panel and catalog version supports hover and focus',async({page})=>{
  await libraryFixture(page);await page.goto('/#/library');
  const songs=page.getByRole('tab',{name:'按歌曲',exact:true});
  await songs.focus();await page.keyboard.press('ArrowRight');
  const resources=page.getByRole('tab',{name:'按资源',exact:true}),panel=page.getByRole('tabpanel',{name:'按资源',exact:true});
  await expect(resources).toBeFocused();await expect(songs).toHaveAttribute('aria-selected','true');
  await page.keyboard.press('Enter');await expect(panel.getByRole('table',{name:'曲库资源'})).toBeVisible();
  expect(await resources.getAttribute('aria-controls')).toBe(await panel.getAttribute('id'));
  const coverage=page.getByText('曲库覆盖率',{exact:true});
  await coverage.hover();await expect(page.getByRole('tooltip')).toContainText('统计清单版本：未知');
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  await coverage.focus();await expect(page.getByRole('tooltip')).toContainText('统计清单版本：未知');
  await expect(coverage).toHaveAccessibleDescription(/统计清单版本：未知/);
  await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
});
