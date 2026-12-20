import {useLayoutEffect, useRef, type RefObject} from 'react';
import {createPresenceComponent, motionTokens, tokens} from '@fluentui/react-components';

const duration = motionTokens.durationNormal;
const reducedMotion = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

// Keep the inline drawer and the adjacent content on the same curve in both directions.
export const SidebarMotion = createPresenceComponent<{dir: 'ltr' | 'rtl'}>(({dir}) => {
  const hidden = {transform: dir === 'rtl' ? 'translateX(100%)' : 'translateX(-100%)', opacity: 0};
  const shown = {transform: 'translateX(0)', opacity: 1};
  const timing = {duration, easing: motionTokens.curveDecelerateMid};
  return {
    enter: {...timing, keyframes: [hidden, shown]},
    exit: {...timing, keyframes: [shown, hidden]},
  };
});

export function useNavigationIndicator(layout: RefObject<HTMLElement | null>, selected: string, visible: boolean) {
  const previous = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    const from = previous.current;
    const to = visible ? layout.current?.querySelector<HTMLElement>('.navigation-items [aria-current="page"]') : null;
    previous.current = to ?? null;
    if (!from?.isConnected || !to || from === to || reducedMotion()) return;

    // Across the gap between navigation groups, move only near the destination.
    const distance = from.getBoundingClientRect().top - to.getBoundingClientRect().top;
    const far = Math.abs(distance) > 90;
    const delta = far ? Math.sign(distance) * 14 : distance;
    const animation = to.animate([
      {transform: `translateY(${delta}px) scaleY(${far ? 0.45 : 1})`},
      {transform: `translateY(${delta * 0.43}px) scaleY(1.45)`, offset: 0.42},
      {transform: 'none'},
    ], {duration, easing: 'cubic-bezier(.22,0,.25,1)', pseudoElement: '::after'});
    return () => animation.cancel();
  }, [layout, selected, visible]);
}

function fadeIn(body: HTMLElement) {
  const fade = body.animate([{opacity: 0.15}, {opacity: 1}], {duration, easing: 'cubic-bezier(.25,.1,.5,1)'});
  return () => fade.cancel();
}

export function usePageMotion(main: RefObject<HTMLElement | null>, page: string) {
  const previous = useRef(page);
  useLayoutEffect(() => {
    if (previous.current === page) return;
    previous.current = page;
    if (reducedMotion()) return;
    const body = main.current?.querySelector<HTMLElement>(':scope > [data-page-body]:not([hidden])');
    if (body) return fadeIn(body);
  }, [main, page]);
}

// Follow the rendered tab order for clicks, keyboard selection and history navigation.
export function useTabMotion(activeId: string | null, layout?: string) {
  const previous = useRef<string | null>(null);
  useLayoutEffect(() => {
    const fromId = previous.current;
    previous.current = activeId;
    if (!activeId || !fromId || reducedMotion()) return;
    const from = document.getElementById(fromId);
    const to = document.getElementById(activeId);
    const panelId = to?.getAttribute('aria-controls');
    const panel = panelId && document.getElementById(panelId);
    if (!from || !to || !panel) return;
    if (from === to) return fadeIn(panel);
    const forward = from.compareDocumentPosition(to) & Node.DOCUMENT_POSITION_FOLLOWING;
    const offset = forward ? tokens.spacingHorizontalM : `calc(-1 * ${tokens.spacingHorizontalM})`;
    const slide = panel.animate([{transform: `translateX(${offset})`}, {transform: 'translateX(0)'}],
      {duration, easing: motionTokens.curveDecelerateMax});
    return () => slide.cancel();
  }, [activeId, layout]);
}
