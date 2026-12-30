(()=>{
  // Install in SWD pages, including their same-origin frames.
  if (window !== top) {
    try { if (location.origin !== top.location.origin) return; }
    catch { return; }
  }
  function installPanelStyles() {
    const style = document.createElement('style');
    style.textContent = `
      a[href], img, [draggable="true"] { -webkit-user-drag: none !important; }
      [draggable="true"][data-swd-vr-drag] { -webkit-user-drag: element !important; }
      .navigation-items a { user-select: none; }
      /* Native popup windows aren't part of the captured WebView visual. */
      select.fui-Select__select, select.fui-Select__select::picker(select) { appearance: base-select; }
      select.fui-Select__select::picker-icon { display: none; }
      /* base-select sizes to the current label. Keep compact controls stable in VR. */
      select.fui-Select__select { align-items: center; min-inline-size: 8rem; }
      select.fui-Select__select option { min-block-size: 32px; }
    `;
    document.head.append(style);
  }
  if (document.head) installPanelStyles();
  else document.addEventListener('DOMContentLoaded', installPanelStyles, {once:true});
  // Also cover selection drags and elements inserted by UI libraries.
  document.addEventListener('dragstart', event => {
    if (!event.target.matches?.('[draggable="true"][data-swd-vr-drag]')) event.preventDefault();
  },true);

  if (window !== top) return;
  let target;
  function keyboardLimit(field){
    return field.type === 'number' || field.maxLength < 0 ? 65536 : Math.min(field.maxLength, 65536);
  }
  function fitText(text, limit){
    if (text.length <= limit) return text;
    // HTML maxlength counts UTF-16 code units. Keep a surrogate pair together.
    return text.slice(0, limit).replace(/[\uD800-\uDBFF]$/, '');
  }
  function open(e){
    const field=e.target;
    if(!(field instanceof HTMLTextAreaElement || (field instanceof HTMLInputElement &&
       ['text','password','search','url','number','email','tel'].includes(field.type))) ||
       field.disabled || field.readOnly)return;
    target=field;
    const limit = keyboardLimit(field);
    if (!limit) return;
    const mode = field.tagName==='TEXTAREA'?'m':field.type==='password'?'p':'s';
    chrome.webview.postMessage(mode+':'+limit+':'+fitText(field.value, limit));
  }
  document.addEventListener('focusin',open);
  document.addEventListener('click',e=>{

    if(e.target===document.activeElement)open(e);
  });
  const pages=['home','timeline','library','network','settings','about'];
  const pageIndex=hash=>pages.indexOf(hash?.replace(/^#\//,''))+1;
  function area(node){
    const link=node?.closest?.('.navigation-items a');
    if(link)return pageIndex(link.hash)||8;
    if(node?.closest?.('.navigation-toggle'))return 7;
    if(node?.closest?.('.navigation-sidebar'))return 8;
    return node?.closest?.('.page-content')?9:0;
  }
  function trace(phase,part){chrome.webview.postMessage('trace:'+phase+':'+part)}
  for(const [phase,type] of ['pointerdown','pointerup','click','dragstart','pointercancel'].entries()){
    document.addEventListener(type,e=>trace(phase,area(e.target)),true);
  }
  addEventListener('hashchange',()=>{
    trace(5,pageIndex(location.hash));
    requestAnimationFrame(()=>requestAnimationFrame(()=>
      trace(6,area(document.querySelector('.navigation-items [aria-current="page"]')))));
  });
  chrome.webview.addEventListener('message',e=>{
    if(typeof e.data!=='string'||!target?.isConnected||target!==document.activeElement)return;
    const proto=target instanceof HTMLInputElement?HTMLInputElement.prototype:HTMLTextAreaElement.prototype;
    Object.getOwnPropertyDescriptor(proto,'value').set.call(target,fitText(e.data, keyboardLimit(target)));
    target.dispatchEvent(new Event('input',{bubbles:true}));
    target.dispatchEvent(new Event('change',{bubbles:true}));
  });
})()
