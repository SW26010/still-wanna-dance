import {expect,test} from '@playwright/test';
import {mockAPI} from './api';
import {navigate} from './navigation';

for (const reducedMotion of ['no-preference','reduce'] as const) {
  test(`navigation motion respects ${reducedMotion}`,async({page})=>{
    await page.emulateMedia({reducedMotion});
    await mockAPI(page);
    await page.goto('/#/settings');
    await page.getByRole('tab',{name:'常规',exact:true}).waitFor();
    // Capture the browser's keyframes at commit time, even on a slow test runner.
    const motions=await page.evaluateHandle(()=>{
      const seen=new Set<Animation>();
      const records:string[]=[];
      new MutationObserver(()=>{
        for(const animation of document.getAnimations()){
          const effect=animation.effect as KeyframeEffect;
          const target=effect.target;
          if(!target||seen.has(animation)||animation instanceof CSSTransition)continue;
          seen.add(animation);
          const first=effect.getKeyframes()[0];
          if(target.matches('[role=tabpanel]')){
            if(first.opacity!==undefined){
              records.push([target.id,'fade',first.opacity,effect.getTiming().duration].join(':'));
              continue;
            }
            // Resolve the first frame's var()/calc() in the same theme without sampling the moving panel.
            const probe=document.createElement('span');
            probe.style.cssText='position:absolute;visibility:hidden;animation:none;transition:none';
            probe.style.transform=String(first.transform);
            target.append(probe);
            const x=new DOMMatrix(getComputedStyle(probe).transform).m41;
            probe.remove();
            records.push([target.id,x,first.opacity??'opaque',effect.getTiming().duration].join(':'));
          }
          if(target.matches('[data-page-body]'))records.push('page:'+first.opacity);
          if(target.matches('.fui-NavItem')&&effect.pseudoElement==='::after')records.push('indicator');
        }
      }).observe(document.body,{subtree:true,attributes:true,attributeFilter:['aria-current','hidden','aria-selected','aria-label','aria-labelledby']});
      return records;
    });
    await page.getByRole('tab',{name:'存储',exact:true}).click();
    await page.goBack();
    await expect(page.getByRole('tab',{name:'常规',exact:true})).toHaveAttribute('aria-selected','true');
    await navigate(page,'关于');
    const help=page.getByRole('tab',{name:'使用帮助',exact:true});
    await help.click();
    await expect(help).toHaveAttribute('aria-selected','true');
    await navigate(page,'曲库');
    const library=page.locator('#library-results');
    await expect(library.locator('.library-cover-grid li').first()).toBeVisible();
    await page.getByRole('tab',{name:'按资源'}).click();
    await expect(library).toHaveAttribute('aria-labelledby','library-tab-resources');
    await page.getByRole('tab',{name:'按歌曲'}).click();
    await expect(library).toHaveAttribute('aria-labelledby','library-tab-songs');
    for(const name of ['切换到列表视图','切换到封面视图'])await page.getByRole('button',{name}).click();
    const records=await motions.jsonValue();
    expect(records.sort()).toEqual(reducedMotion==='reduce'?[]:[
      'settings-panel-storage:12:opaque:200',
      'settings-panel-application:-12:opaque:200',
      'about-panel:12:opaque:200','indicator','page:0.15',
      'library-results:12:opaque:200','library-results:-12:opaque:200','indicator','page:0.15',
      'library-results:fade:0.15:200','library-results:fade:0.15:200',
    ].sort());
  });
}
