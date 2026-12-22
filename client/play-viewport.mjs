/** Layout coordinates stay stable under pinch zoom. The visible intersection is
 * for overlays; game tiers use the allocated host, never the keyboard height. */
export function measurePlayViewport(doc, host) {
  const win = doc.defaultView;
  const root = doc.documentElement;
  const vv = win?.visualViewport;
  const layoutWidth = root?.clientWidth || win?.innerWidth || 0;
  const layoutHeight = root?.clientHeight || win?.innerHeight || 0;
  const visualLeft = vv?.offsetLeft || 0, visualTop = vv?.offsetTop || 0;
  const visualWidth = vv?.width || layoutWidth, visualHeight = vv?.height || layoutHeight;
  const style = root && win?.getComputedStyle?.(root);
  const inset = side => parseFloat(style?.getPropertyValue(`--safe-${side}`)) || 0;
  const left = Math.max(visualLeft, inset('left'));
  const top = Math.max(visualTop, inset('top'));
  const right = Math.min(visualLeft + visualWidth, layoutWidth - inset('right'));
  const bottom = Math.min(visualTop + visualHeight, layoutHeight - inset('bottom'));
  const box = host?.getBoundingClientRect?.();
  return {
    layoutWidth, layoutHeight, visualWidth, visualHeight, visualLeft, visualTop,
    visualScale: vv?.scale || 1, orientation: layoutWidth > layoutHeight ? 'landscape' : 'portrait',
    left, top, right, bottom,
    usableWidth: Math.max(0, Math.min(right, box?.right ?? right) - Math.max(left, box?.left ?? left)),
    usableHeight: Math.max(0, Math.min(bottom, box?.bottom ?? bottom) - Math.max(top, box?.top ?? top)),
  };
}

/** One scheduled read per frame, including rotations that stay in the same media query. */
export function observePlayViewport(doc, host, update) {
  const win = doc.defaultView;
  if (!win?.requestAnimationFrame) return () => {};
  let frame = null;
  const schedule = () => {
    if (frame !== null) return;
    frame = win.requestAnimationFrame(() => {
      frame = null;
      const view = measurePlayViewport(doc, host);
      if (view.layoutWidth && view.layoutHeight) update(view);
    });
  };
  const events = [[win, 'resize'], [win, 'orientationchange'], [win, 'pageshow'],
    [win.visualViewport, 'resize'], [win.visualViewport, 'scroll']];
  for (const [target, type] of events) target?.addEventListener?.(type, schedule);
  const observer = win.ResizeObserver && new win.ResizeObserver(schedule);
  // Inset changes alter the host's inner allocation, but the header's outer cost.
  if (host) observer?.observe(host);
  const header = doc.querySelector?.('header.appbar');
  if (header) observer?.observe(header, { box: 'border-box' });
  schedule();
  return () => {
    observer?.disconnect();
    if (frame !== null) win.cancelAnimationFrame?.(frame);
    for (const [target, type] of events) target?.removeEventListener?.(type, schedule);
  };
}
