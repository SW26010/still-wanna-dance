import {test,expect} from '@playwright/test';
import {mockAPI,statisticsFixture} from './api';
import {navigate} from './navigation';

const record=(id:number)=>({id,at:Date.now()-id*1000,completedAt:Date.now()-id*1000+800,resource:'a'.repeat(32),songID:id===1?'42':'',songTitle:id===1?'星河 · 测试歌曲':'',method:'GET',range:'bytes=0-99',elapsedMS:800,bytes:id===2?0:50,responseBytes:id===2?null:100,status:id===2?502:206,outcome:id===2?'failed':'canceled',firstBodyNS:id===2?null:10000000,firstBodyBlocking:id===2?null:true,songs:[{id:'999',title:'当前关联不是真实请求身份'}]});

test('request results explain terminal causes and preserve unknown legacy reasons',async({page},info)=>{
  await mockAPI(page);
  const cases=[
    ['expired',206,'等待超时','下载截止时间'],
    ['timeout',504,'处理异常','未记录具体类别'],
    ['playback_info_failed',504,'信息获取失败','有效的歌曲播放地址或必要信息'],
    ['playback_info_failed',502,'信息获取失败','有效的歌曲播放地址或必要信息'],
    ['blocked',403,'歌曲已屏蔽','在请求时被设为屏蔽'],
    ['canceled',200,'请求中断','客户端取消或连接断开'],
    ['aborted',206,'处理异常','响应传输被中止'],
    ['incomplete',200,'处理异常','少于本次响应应交付'],
    ['failed',403,'处理异常','本次请求未能正常完成'],
    ['failed',504,'处理异常','本次请求未能正常完成'],
    ['failed',200,'处理异常','本次请求未能正常完成'],
    ['completed',206,'完成','本次请求的视频响应已处理完成。'],
    ['completed',304,'完成','本次 HTTP 响应已结束'],
    ['unrecognized',0,'结果未知','没有可识别的结果'],
    ['',504,'结果未知','没有可识别的结果'],
  ] as const;
  await page.route('**/api/history?*',r=>r.fulfill({json:{storageID:'fixture',requests:cases.map(([outcome,status],index)=>({...record(index+1),outcome,status})),total:cases.length,hasMore:false}}));
  await page.goto('/#/timeline');
  const rows=page.getByRole('table',{name:'请求历史列表',exact:true}).locator('tbody tr');
  for(const [index,[,status,label,description]] of cases.entries()){
    const result=rows.nth(index).getByRole('cell').nth(3).getByText(label,{exact:true});
    await expect(rows.nth(index).getByRole('cell').nth(3).getByText(`HTTP ${status||'未返回'}`,{exact:true})).toBeVisible();
    await expect(result).toBeVisible();
    await result.hover();
    await expect(page.getByRole('tooltip')).toContainText(description);
    await expect(page.getByRole('tooltip')).not.toContainText(`HTTP ${status||'未返回'}`);
    await page.keyboard.press('Escape');await page.mouse.move(0,0);
    await result.focus();
    await expect(page.getByRole('tooltip')).toContainText(description);
    await expect(result).toHaveAccessibleDescription(new RegExp(description));
    await page.keyboard.press('Escape');
    await expect(page.getByRole('tooltip')).toHaveCount(0);
  }
  await page.getByRole('button',{name:'请求 1 的明细',exact:true}).focus();await page.keyboard.press('Enter');
  await expect(page.getByRole('group',{name:'请求 1 的明细',exact:true})).toContainText('等待超时 · 已超过本次播放所需数据的下载截止时间');
  await page.keyboard.press('Escape');
  await page.screenshot({path:info.outputPath('request-outcomes.png'),fullPage:true,animations:'disabled'});
});

test('adjacent cancellation filter resets pagination and follows the current program run',async({page,context})=>{
  const api=await mockAPI(page),queries:URLSearchParams[]=[];
  const explanation='同一视频的前一次请求中断、后一次完成，通常是游戏播放器的正常行为。';
  await page.route('**/api/history?*',route=>{
    const q=new URL(route.request().url()).searchParams;queries.push(q);
    const requests=q.get('cursor')?[record(3)]:q.get('hideAdjacentCanceled')==='true'?[{...record(2),outcome:'completed',status:206}]:[record(1),{...record(2),outcome:'completed',status:206}];
    return route.fulfill({json:{storageID:'fixture',requests,total:q.get('hideAdjacentCanceled')==='true'?51:52,hasMore:!q.get('cursor'),nextCursor:q.get('cursor')?'':'next'}});
  });
  await page.goto('/#/timeline');
  const option=page.getByRole('checkbox',{name:'隐藏相邻中断请求',exact:true});
  const canceled=page.getByRole('button',{name:'请求 1 的明细',exact:true});
  await expect(option).toBeChecked();await expect(canceled).toHaveCount(0);
  await page.getByText('隐藏相邻中断请求',{exact:true}).hover();
  await expect(page.getByRole('tooltip')).toHaveText(explanation);
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  await option.focus();await expect(page.getByRole('tooltip')).toHaveText(explanation);
  await expect(option).toHaveAccessibleDescription(explanation);
  await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
  await page.getByRole('button',{name:'下一页历史',exact:true}).click();
  await expect(page.getByText('第2页',{exact:true})).toBeVisible();
  await option.focus();await page.keyboard.press('Space');
  await expect(option).not.toBeChecked();await expect(option).toBeFocused();
  await expect(canceled).toBeVisible();await expect(page.getByText('第1页 · 自动刷新',{exact:true})).toBeVisible();
  expect(queries.at(-1)?.get('cursor')).toBe('');expect(queries.at(-1)?.get('hideAdjacentCanceled')).toBe('false');
  await navigate(page,'设置');await navigate(page,'历史');
  await expect(option).not.toBeChecked();await expect(canceled).toBeVisible();
  await page.reload();await expect(option).not.toBeChecked();await expect(canceled).toBeVisible();
  await page.getByRole('button',{name:'下一页历史',exact:true}).click();
  await expect(page.getByText('第2页',{exact:true})).toBeVisible();
  const other=await context.newPage();await mockAPI(other);await other.goto('/#/timeline');
  const otherOption=other.getByRole('checkbox',{name:'隐藏相邻中断请求',exact:true});
  await expect(otherOption).not.toBeChecked();
  queries.length=0;
  await otherOption.check();
  await expect(option).toBeChecked();
  await expect(page.getByText('第1页 · 自动刷新',{exact:true})).toBeVisible();
  expect(queries.some(q=>q.get('hideAdjacentCanceled')==='true'&&q.get('cursor')==='')).toBe(true);
  expect(queries.some(q=>q.get('hideAdjacentCanceled')==='true'&&q.get('cursor'))).toBe(false);
  await other.evaluate(()=>localStorage.setItem('swd-history-show-adjacent-canceled-run','previous-run'));
  await page.reload();await expect(option).toBeChecked();await expect(canceled).toHaveCount(0);
  expect(api.calls.filter(c=>c.path.startsWith('settings'))).toHaveLength(0);
});

test('remote history filtering recovers focus only inside replaced results',async({page,context})=>{
  await mockAPI(page);
  await page.route('**/api/history?*',route=>route.fulfill({json:{
    storageID:'fixture',requests:[record(1)],hasMore:true,nextCursor:'next',
  }}));
  await page.goto('/#/timeline');
  const other=await context.newPage();await mockAPI(other);await other.goto('/#/timeline');
  const filter={name:'隐藏相邻中断请求',exact:true};
  const results=page.getByLabel('历史查询结果',{exact:true});
  const next=page.getByRole('button',{name:'下一页历史',exact:true});
  for(const name of ['按收到时间排序','下一页历史','查询历史']){
    await page.bringToFront();
    await expect(next).toBeEnabled();
    const target=page.getByRole('button',{name,exact:true});
    await target.focus();await expect(target).toBeFocused();
    const checked=await page.getByRole('checkbox',filter).isChecked();
    await other.bringToFront();await other.getByRole('checkbox',filter).click();
    await expect(page.getByRole('checkbox',filter)).toBeChecked({checked:!checked});
    await page.bringToFront();await expect(next).toBeEnabled();
    await expect(name==='查询历史'?target:results).toBeFocused();
  }
});

for(const [width,scheme] of [[1280,'light'],[390,'dark'],[320,'light']] as const)test(`response sources use frozen bytes and fit ${width}px ${scheme}`,async({page},info)=>{
  await mockAPI(page);await page.setViewportSize({width,height:900});await page.emulateMedia({colorScheme:scheme,forcedColors:width===320?'active':'none'});
  const sources={downloadBytes:1048576,cacheBytes:2097152,localBytes:1048576};
  await page.route('**/api/history/stats*',r=>r.fulfill({json:statisticsFixture({sources,sourceSamples:6})}));
  await page.route('**/api/history?*',r=>r.fulfill({json:{storageID:'fixture',requests:[{...record(1),sources},{...record(2),sources:{downloadBytes:0,cacheBytes:0,localBytes:0}},record(3),...(['downloadBytes','cacheBytes','localBytes'] as const).map((key,i)=>({...record(i+4),sources:{downloadBytes:0,cacheBytes:0,localBytes:0,[key]:100}}))],total:6,hasMore:false,nextCursor:''}}));
  await page.goto('/#/timeline');
  const summary=page.getByRole('region',{name:'响应来源统计'});
  const heading=summary.getByRole('heading',{name:'响应来源',exact:true});
  await expect(heading).toBeVisible();
  await heading.focus();await expect(page.getByRole('tooltip')).toHaveText('视频响应中，下载、缓存和本地视频各自所占的比例。');await page.keyboard.press('Escape');
  await expect(summary.getByText('下载 25%',{exact:true})).toBeVisible();
  await expect(summary.getByText('缓存 50%',{exact:true})).toBeVisible();
  await expect(summary.getByText('本地视频 25%',{exact:true})).toBeVisible();
  const row=page.getByRole('row').filter({has:page.getByRole('link',{name:'ID 42',exact:true})});
  await expect(row).toContainText('下载 25%');await expect(row).toContainText('缓存 50%');
  await expect(row).toContainText('本地 25%');
  const rows=page.getByRole('table',{name:'请求历史列表'}).locator('tbody tr');
  await expect(rows.nth(1).getByRole('cell').nth(5)).toHaveText('—');
  await expect(rows.nth(2).getByRole('cell').nth(5)).toHaveText('未知');
  for(const [index,label] of ['下载','缓存','本地'].entries())await expect(rows.nth(index+3).getByRole('cell').nth(5)).toHaveText(label);
  const shares=row.getByRole('cell').nth(5);
  expect(await shares.getByText('本地 25%',{exact:true}).evaluate(el=>el.getBoundingClientRect().top)).toBeGreaterThan(await shares.getByText('下载 25%',{exact:true}).evaluate(el=>el.getBoundingClientRect().top));
  const delivery=row.getByRole('cell').nth(4);
  await expect(delivery).toHaveText('50%');
  await delivery.getByText('50%',{exact:true}).hover();
  await expect(page.getByRole('tooltip')).toHaveText('已写出 50 B / 应交付 100 B');
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  const resource=row.getByRole('link',{name:'a'.repeat(12)+'…',exact:true});
  await resource.focus();await expect(page.getByRole('tooltip')).toHaveText('a'.repeat(32));
  await expect(resource).toHaveAttribute('href','#/library?view=resources&q=md5%3A'+'a'.repeat(32));
  await page.keyboard.press('Escape');
  await row.getByRole('button',{name:'请求 1 的明细',exact:true}).hover();
  await expect(page.getByRole('group',{name:'请求 1 的明细',exact:true})).toContainText('a'.repeat(32));
  await page.keyboard.press('Escape');await page.mouse.move(0,0);
  await page.getByRole('button',{name:'查询全部记录',exact:true}).click();await expect(summary).toContainText('缓存 50%');
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.evaluate(()=>scrollTo(0,0));
  await page.screenshot({path:info.outputPath('response-sources.png'),fullPage:true,animations:'disabled'});
});

test('source refresh retains data and reports failures without showing zero',async({page})=>{
  const api=await mockAPI(page);let fail=false;
  await page.route('**/api/history/stats*',r=>fail?r.fulfill({status:500,body:'failed'}):r.fulfill({json:statisticsFixture({sources:{downloadBytes:8,cacheBytes:0,localBytes:0}})}));
  await page.goto('/#/timeline');const summary=page.getByRole('region',{name:'响应来源统计'});
  await expect(summary).toContainText('下载 100%');fail=true;
  await api.historyChanged();
  await expect(page.getByText('统计读取失败。当前显示上次结果。',{exact:true})).toBeVisible();await expect(summary).toContainText('下载 100%');
});

for(const populated of [false,true])test(`automatic history refresh preserves visible results and controls (${populated?'rows':'empty'})`,async({page})=>{
  const api=await mockAPI(page);await page.clock.install();let reads=0,latencyReads=0,release!:()=>void;
  const pending=new Promise<void>(resolve=>{release=resolve;});
  const requests=populated?[record(1)]:[];
  await page.route('**/api/history?*',async route=>{reads++;const refresh=reads>1;if(refresh)await pending;await route.fulfill({json:{storageID:'fixture',requests:refresh?[...requests,record(3)]:requests,total:requests.length+(refresh?1:0),hasMore:false,nextCursor:''}});});
  await page.route('**/api/history/stats*',async route=>{latencyReads++;if(latencyReads>1)await pending;await route.fallback();});
  await page.goto('/#/timeline');
  const result=populated?page.getByRole('link',{name:'ID 42',exact:true}):page.getByText('当前筛选条件下暂无请求记录。',{exact:true});
  await expect(result).toBeVisible();
  const pager=page.getByRole('navigation',{name:'历史分页',exact:true});
  await expect(pager.getByRole('status')).toHaveText('第1页 · 自动刷新');
  const table=page.getByRole('table',{name:'请求历史列表',exact:true}),position=await table.boundingBox();
  await expect(page.getByRole('region',{name:'响应来源统计',exact:true})).toHaveAttribute('aria-busy','false');
  await page.clock.fastForward(60100);expect(latencyReads).toBe(1);expect(reads).toBe(1);
  await api.historyChanged();await expect.poll(()=>reads).toBe(2);await expect.poll(()=>latencyReads).toBe(2);
  await expect(result).toBeVisible({timeout:1000});
  await expect(page.getByRole('button',{name:'刷新本页',exact:true})).toHaveCount(0);
  await expect(page.getByRole('checkbox',{name:'暂停请求刷新',exact:true})).toHaveCount(0);
  await expect(page.getByRole('button',{name:'按收到时间排序',exact:true})).toBeEnabled({timeout:1000});
  await expect(page.getByRole('region',{name:'响应来源统计',exact:true})).toHaveAttribute('aria-busy','true');
  expect(await table.boundingBox()).toEqual(position);
  release();await expect(page.getByRole('button',{name:'请求 3 的明细',exact:true})).toBeVisible();
  await expect(pager).toContainText('第1页 · 自动刷新');
});

test('paging during a background refresh ignores its late response',async({page})=>{
  const api=await mockAPI(page);await page.clock.install();let reads=0,release!:()=>void,complete!:()=>void;
  const pending=new Promise<void>(resolve=>{release=resolve;}),finished=new Promise<void>(resolve=>{complete=resolve;});
  await page.route('**/api/history?*',async route=>{
    const next=new URL(route.request().url()).searchParams.get('cursor')==='next';
    if(next){await route.fulfill({json:{storageID:'fixture',requests:[record(3)],total:51,hasMore:false,nextCursor:''}});return;}
    reads++;const refresh=reads>1;
    if(refresh)await pending;
    await route.fulfill({json:{storageID:'fixture',requests:[record(refresh?2:1)],total:51,hasMore:true,nextCursor:'next'}}).catch(()=>{});
    if(refresh)complete();
  });
  await page.goto('/#/timeline');await expect(page.getByRole('button',{name:'请求 1 的明细',exact:true})).toBeVisible();
  await api.historyChanged();await expect.poll(()=>reads).toBe(2);
  await page.getByRole('button',{name:'下一页历史',exact:true}).click();
  await expect(page.getByRole('button',{name:'请求 3 的明细',exact:true})).toBeVisible();
  release();await finished;
  await expect(page.getByText('第2页',{exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'请求 2 的明细',exact:true})).toHaveCount(0);
});

test('history events coalesce list and statistics reads without losing focus',async({page})=>{
  // Observe browser delivery so the held read cannot overtake a sent frame.
  await page.addInitScript(()=>{
    const historyDelivery={received:0};
    Object.assign(window,{historyDelivery});
    // Record tagged frame consumption at the MessageEvent data boundary.
    const descriptor=Object.getOwnPropertyDescriptor(MessageEvent.prototype,'data')!;
    Object.defineProperty(MessageEvent.prototype,'data',{...descriptor,get(){
      const data=descriptor.get!.call(this);
      if(typeof data==='string'&&data.includes('"fixtureSequence":')){
        const value=JSON.parse(data);
        if(value.event==='history'&&Number.isSafeInteger(value.fixtureSequence))historyDelivery.received=value.fixtureSequence;
      }
      return data;
    }});
  });
  const api=await mockAPI(page);let reads=0,release!:()=>void;
  const burst=8;
  const delivered=()=>page.evaluate(()=>(window as Window&{historyDelivery:{received:number}}).historyDelivery.received);
  await page.routeWebSocket(/\/api\/history\/events(?:\?|$)/,socket=>{
    let frames=0;
    const server=socket.connectToServer();
    server.onMessage(async message=>{
      // Deliver the burst's last frame after the POST has already returned.
      const sequence=++frames;
      if(sequence===burst+2)await new Promise(resolve=>setTimeout(resolve,200));
      socket.send(JSON.stringify({...JSON.parse(String(message)),fixtureSequence:sequence}));
    });
  });
  const pending=new Promise<void>(resolve=>{release=resolve;});
  await page.route('**/api/history?*',async route=>{
    const read=++reads;
    if(read===2)await pending;
    if(read>=3)await expect.poll(delivered).toBe(burst+2);
    await route.fulfill({json:{storageID:'fixture',requests:read<3?[record(1)]:[record(1),record(3)],total:read<3?1:2,hasMore:false,nextCursor:''}});
  });
  await page.goto('/#/timeline');
  const details=page.getByRole('button',{name:'请求 1 的明细',exact:true});
  await details.focus();await page.keyboard.press('Enter');await expect(page.getByRole('group',{name:'请求 1 的明细',exact:true})).toBeVisible();
  const summaryReads=api.calls.filter(c=>['history/stats'].includes(c.path)).length;
  await api.historyChanged();await expect.poll(()=>reads).toBe(2);
  const beforeBurst=await delivered();
  expect(beforeBurst).toBe(2);
  for(let i=0;i<burst;i++)await api.historyChanged();
  await expect.poll(delivered).toBe(beforeBurst+burst);
  expect(reads).toBe(2);
  release();await expect(page.getByRole('button',{name:'请求 3 的明细',exact:true})).toBeVisible();
  await expect(page.getByRole('table',{name:'请求历史列表',exact:true})).toHaveAttribute('aria-busy','false');
  expect(reads).toBe(3);
  await expect(page.getByRole('group',{name:'请求 1 的明细',exact:true})).toBeVisible();
  await expect(details).toBeFocused();
  await expect.poll(()=>api.calls.filter(c=>c.path==='history/stats').length).toBe(summaryReads+2);
});

test('history reconnects and resumes with fresh data, releases hidden subscriptions, and can retry a failed query',async({page})=>{
  const api=await mockAPI(page);let id=1,fail=false,reads=0;
  await page.route('**/api/history?*',route=>{reads++;return fail?route.fulfill({status:500,body:'failed'}):route.fulfill({json:{storageID:'fixture',requests:[record(id)],total:1,hasMore:false,nextCursor:''}});});
  const streams=async()=>((await(await page.request.get('/__fixture/streams?id='+api.fixtureID)).json()).history||0);
  await page.goto('/#/timeline');await expect(page.getByRole('button',{name:'请求 1 的明细',exact:true})).toBeVisible();
  await expect.poll(streams).toBe(1);
  id=3;
  await page.request.post('/__fixture/disconnect',{data:{id:api.fixtureID,kind:'history'}});
  await expect(page.getByRole('listitem').getByText('历史更新连接已断开，正在重新连接…',{exact:true})).toBeVisible();
  await expect(page.getByRole('button',{name:'请求 3 的明细',exact:true})).toBeVisible({timeout:10000});
  await expect(page.getByRole('listitem').getByText('历史更新连接已断开，正在重新连接…',{exact:true})).toHaveCount(0);
  await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));});
  await expect.poll(streams).toBe(0);
  id=4;const before=reads;await api.historyChanged();expect(reads).toBe(before);
  await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>false});document.dispatchEvent(new Event('visibilitychange'));});
  await expect(page.getByRole('button',{name:'请求 4 的明细',exact:true})).toBeVisible();
  await expect.poll(streams).toBe(1);
  await navigate(page,'设置');await expect.poll(streams).toBe(0);
  id=5;await api.historyChanged();await navigate(page,'历史');
  await expect(page.getByRole('button',{name:'请求 5 的明细',exact:true})).toBeVisible();
  fail=true;await api.historyChanged();
  await expect(page.getByLabel('历史查询结果',{exact:true})).toContainText('历史读取失败，请重新查询。');
  await expect(page.getByRole('button',{name:'请求 5 的明细',exact:true})).toHaveCount(0);
  fail=false;await page.getByRole('button',{name:'查询历史',exact:true}).click();
  await expect(page.getByRole('button',{name:'请求 5 的明细',exact:true})).toBeVisible();
  await expect.poll(streams).toBe(1);
});

test('history can requery while its event connection is disconnected',async({page})=>{
  await mockAPI(page);let fail=true;
  await page.routeWebSocket('**/api/history/events',socket=>{if(fail)void socket.close();else socket.connectToServer();});
  await page.goto('/#/timeline');
  await expect(page.getByRole('listitem').getByText('历史更新连接已断开，正在重新连接…',{exact:true})).toBeVisible();
  await expect(page.getByRole('progressbar',{name:'正在读取历史'})).toHaveCount(0);
  fail=false;await page.getByRole('button',{name:'查询历史',exact:true}).click();
  await expect(page.getByText('当前筛选条件下暂无请求记录。',{exact:true})).toBeVisible();
  await expect(page.getByRole('listitem').getByText('历史更新连接已断开，正在重新连接…',{exact:true})).toHaveCount(0);
});

test('history pages beyond 500 without growing the DOM; statistics follow page reads without list filters',async({page})=>{
  await mockAPI(page);const queries:URLSearchParams[]=[];let latencyReads=0;
  await page.route('**/api/history?*',r=>{const q=new URL(r.request().url()).searchParams;queries.push(q);const index=Number(q.get('cursor')||0),total=q.has('to')?50:650;return r.fulfill({json:{storageID:'fixture',requests:Array.from({length:50},(_,i)=>record(index*50+i+1)),total,hasMore:(index+1)*50<total,nextCursor:String(index+1)}});});
  await page.route('**/api/history/stats*',r=>{latencyReads++;return r.fulfill({json:statisticsFixture({blocking:{samples:20,p50MS:10,p95MS:80}})});});
  await page.clock.install();await page.goto('/#recent');
  await expect(page.getByRole('heading',{level:1,name:'历史'})).toBeVisible();
  await expect(page.getByText('P50 10 ms · P95 80 ms',{exact:true})).toBeVisible();
  await page.getByRole('heading',{name:'响应时间',exact:true}).hover();
  await expect(page.getByRole('tooltip')).toContainText('从收到请求到首次返回视频正文的时间');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('link',{name:'ID 42',exact:true})).toBeVisible();
  await expect(page.getByText('当前关联不是真实请求身份',{exact:false})).toHaveCount(0);
  const delivery=page.getByRole('row').filter({hasText:'处理异常'}).getByRole('cell').nth(4);
  await expect(delivery).toHaveText('—');
  await delivery.getByText('—',{exact:true}).focus();
  await expect(page.getByRole('tooltip')).toHaveText('已写出 0 B / 应交付未知');
  await page.keyboard.press('Escape');
  for(let n=2;n<=12;n++){
    await page.getByRole('button',{name:'下一页历史',exact:true}).click();
    await expect(page.getByText(`第${n}页`,{exact:true})).toBeVisible();
    await expect(page.getByRole('button',{name:/^请求 \d+ 的明细$/})).toHaveCount(50);
  }
  await expect(page.getByLabel('历史查询结果',{exact:true})).toBeFocused();
  const reads=queries.length;await page.clock.fastForward(5100);expect(queries).toHaveLength(reads);
  await page.getByRole('button',{name:'上一页历史',exact:true}).click();await expect(page.getByText('第11页',{exact:true})).toBeVisible();
  await page.getByLabel('开始',{exact:true}).fill('2026-10-21T01:00');await page.getByLabel('结束',{exact:true}).fill('2026-10-22T01:00');
  await page.getByRole('button',{name:'查询历史',exact:true}).click();await expect(page.getByText('第1页',{exact:true})).toBeVisible();
  expect(queries.at(-1)?.get('cursor')).toBe('');expect(Number(queries.at(-1)?.get('to'))-Number(queries.at(-1)?.get('from'))).toBe(86400000);await expect.poll(()=>latencyReads).toBeGreaterThan(1);
  await page.getByRole('button',{name:'查询全部记录',exact:true}).click();await expect.poll(()=>queries.at(-1)?.has('from')).toBe(false);
});

for(const [width,scheme] of [[1280,'light'],[390,'dark'],[320,'light']] as const)test(`timeline fits ${width}px ${scheme} and preserves unknown facts`,async({page},info)=>{
  await mockAPI(page);await page.setViewportSize({width,height:900});await page.emulateMedia({colorScheme:scheme,forcedColors:width===320?'active':'none'});
  const title='星河 · 很长的歌曲名称 / '.repeat(15);
  await page.route('**/api/history?*',r=>r.fulfill({json:{storageID:'fixture',requests:[{...record(1),songTitle:title},record(2),{...record(3),completedAt:null,resource:'',outcome:'aborted'},{...record(4),songID:'404',outcome:'playback_info_failed'}],total:4,hasMore:false,nextCursor:''}}));
  await page.goto('/#/timeline');
  await expect(page.getByRole('region',{name:'响应时间',exact:true}).getByText('—',{exact:true})).toHaveCount(2);
  await expect(page.getByRole('region',{name:'响应来源统计',exact:true}).getByText('—',{exact:true})).toBeVisible();
  await expect(page.getByText('结束：未知',{exact:true})).toBeVisible();
  const outcome=page.getByRole('table',{name:'请求历史列表',exact:true}).locator('tbody tr').nth(2).getByText('处理异常',{exact:true});
  await expect(outcome).toBeVisible();
  await outcome.hover();
  await expect(page.getByRole('tooltip')).toContainText('响应传输被中止，未记录更具体的原因。');
  await page.keyboard.press('Escape');
  const table=page.getByRole('table',{name:'请求历史列表',exact:true});
  await expect(table.getByRole('columnheader')).toHaveCount(7);
  await expect(table.getByRole('columnheader',{name:'详情',exact:true})).toHaveText('');
  expect((await table.locator('tbody tr').first().getByRole('cell').last().boundingBox())!.width).toBeLessThan(60);
  await expect(table.locator('tbody tr').first().getByRole('link').nth(1)).toHaveCSS('font-family',/Consolas|monospace/);
  const songCell=table.locator('tbody tr').first().getByRole('cell').nth(1),songName=songCell.getByText(title,{exact:true});
  await expect(songName).toBeVisible();
  expect(await songName.evaluate(el=>el.scrollWidth>el.clientWidth)).toBe(true);
  const songBox=await songName.boundingBox(),idBox=await songCell.getByRole('link',{name:'ID 42',exact:true}).boundingBox();
  expect(idBox!.y).toBeGreaterThanOrEqual(songBox!.y+songBox!.height-1);
  await expect(songCell.getByRole('link')).toHaveAttribute('href','#/library?view=songs&q=id%3A42');
  await expect(table.locator('tbody tr').nth(1).getByRole('cell').nth(1)).toHaveText('未知');
  await expect(table.locator('tbody tr').nth(3).getByRole('cell').nth(1)).toContainText('未知名称');
  await expect(table.getByRole('link',{name:'ID 404',exact:true})).toBeVisible();
  await expect(table.getByRole('button',{name:/按请求歌曲排序|按视频资源排序/})).toHaveCount(0);
  for(const [label,description] of [['交付','已写出字节']] as const){
    const target=table.getByRole('columnheader',{name:label,exact:true}).getByText(label,{exact:true});
    await target.hover();await expect(page.getByRole('tooltip')).toContainText(description);
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
    await page.mouse.move(0,0);await target.focus();
    await expect(page.getByRole('tooltip')).toContainText(description);
    await expect(target).toHaveAccessibleDescription(new RegExp(description));
    await page.keyboard.press('Escape');await expect(page.getByRole('tooltip')).toHaveCount(0);
  }
  await expect(table.getByRole('button',{name:/交付比例说明|请求来源说明/})).toHaveCount(0);
  await page.getByLabel('历史查询结果',{exact:true}).screenshot({path:info.outputPath('history-table.png'),animations:'disabled'});
  await page.getByRole('button',{name:'请求 1 的明细',exact:true}).focus();await page.keyboard.press('Enter');
  await expect(page.getByLabel('请求 1 的明细',{exact:true}).getByText(title,{exact:true})).toBeVisible();
  await expect(page.getByLabel('请求 1 的明细',{exact:true}).getByText('10 ms · Blocking',{exact:true})).toBeVisible();
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('timeline.png'),fullPage:true,animations:'disabled'});
});

test('timeline retains filters across navigation and rejects inverted date ranges',async({page})=>{
  const api=await mockAPI(page);await page.goto('/#/timeline');
  await page.getByLabel('开始',{exact:true}).fill('2026-10-23T01:00');await page.getByLabel('结束',{exact:true}).fill('2026-10-22T01:00');
  const count=api.calls.filter(c=>c.path==='history').length;
  await page.getByRole('button',{name:'查询历史',exact:true}).click();await expect(page.getByText('结束时间必须晚于开始时间。',{exact:true})).toBeVisible();expect(api.calls.filter(c=>c.path==='history')).toHaveLength(count);
  await navigate(page,'设置');await navigate(page,'历史');await expect(page.getByLabel('开始',{exact:true})).toHaveValue('2026-10-23T01:00');
});

for(const width of [320,1280])test(`date errors stay with their field without overlapping controls at ${width}px`,async({page},info)=>{
  await mockAPI(page);await page.setViewportSize({width,height:900});await page.goto('/#/timeline');
  const from=page.getByLabel('开始',{exact:true}),to=page.getByLabel('结束',{exact:true});
  const query=page.getByRole('button',{name:'查询历史',exact:true});
  for(const [name,input] of [['开始',from],['结束',to]] as const){
    const labelBox=await page.getByText(name,{exact:true}).boundingBox(),inputBox=await input.boundingBox();
    expect(labelBox!.x+labelBox!.width).toBeLessThanOrEqual(inputBox!.x);
    expect(Math.abs(labelBox!.y+labelBox!.height/2-inputBox!.y-inputBox!.height/2)).toBeLessThanOrEqual(1);
  }
  if(width===1280){
    const controls=await Promise.all([from,to,query,page.getByRole('button',{name:'查询全部记录',exact:true})].map(control=>control.boundingBox()));
    for(const box of controls)expect(Math.abs(box!.y-controls[0]!.y)).toBeLessThanOrEqual(1);
  }
  await from.fill('2026-10-23T01:00');await to.fill('2026-10-22T01:00');
  await query.click();
  await expect(to).toHaveAttribute('aria-invalid','true');
  await expect(to).toHaveAccessibleDescription('结束时间必须晚于开始时间。');
  const message=page.getByText('结束时间必须晚于开始时间。',{exact:true});
  const inputBox=await to.boundingBox(),messageBox=await message.boundingBox(),queryBox=await query.boundingBox();
  expect(messageBox!.y).toBeGreaterThanOrEqual(inputBox!.y+inputBox!.height);
  expect(queryBox!.x>=messageBox!.x+messageBox!.width||queryBox!.y>=messageBox!.y+messageBox!.height).toBe(true);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true);
  await page.screenshot({path:info.outputPath('date-validation.png'),animations:'disabled'});
  await to.fill('2026-10-24T01:00');await expect(to).not.toHaveAttribute('aria-invalid','true');
  await expect(message).toHaveCount(0);
});
