function enableDiagramZoom(figure, output, svg) {
  const viewBox = svg.viewBox.baseVal;
  const width = viewBox.width || svg.getBoundingClientRect().width;
  const height = viewBox.height || svg.getBoundingClientRect().height;
  if (!width || !height) return;

  const tools = figure.querySelector('.diagram-tools');
  const smaller = tools.querySelector('[data-zoom="out"]');
  const larger = tools.querySelector('[data-zoom="in"]');
  const fit = tools.querySelector('[data-zoom="fit"]');
  const display = tools.querySelector('output');
  const stage = document.createElement('div');
  stage.className = 'diagram-stage';
  output.replaceChildren(stage);
  stage.append(svg);
  const padding = parseFloat(getComputedStyle(stage).paddingInlineStart) * 2;
  const minZoom = .5;
  const maxZoom = 8;
  const zoomStep = 1.25;
  let fittedScale = 1;
  let zoom = 1;
  let viewportWidth;
  let viewportHeight;

  output.style.setProperty('--diagram-native-width', `${width}px`);
  output.tabIndex = 0;
  output.setAttribute('role', 'region');
  output.setAttribute('aria-label', 'Diagram canvas');
  output.setAttribute('aria-description', 'Use arrow keys to pan when zoomed in.');

  const clamp = (value, min, max) => Math.min(max, Math.max(min, value));
  const center = () => {
    const rect = output.getBoundingClientRect();
    return {x: rect.left + output.clientWidth / 2, y: rect.top + output.clientHeight / 2};
  };

  function pointAt({x, y}) {
    const bounds = svg.getBoundingClientRect();
    return {
      x: clamp((x - bounds.left) / bounds.width, 0, 1),
      y: clamp((y - bounds.top) / bounds.height, 0, 1),
    };
  }

  function draw(point, anchor) {
    output.style.setProperty('--diagram-width', `${width * fittedScale * zoom}px`);
    const bounds = svg.getBoundingClientRect();
    output.scrollBy(bounds.left + bounds.width * point.x - anchor.x,
      bounds.top + bounds.height * point.y - anchor.y);
    display.value = `${Math.round(zoom * 100)}%`;
    smaller.disabled = zoom === minZoom;
    larger.disabled = zoom === maxZoom;
    output.classList.toggle('is-pannable', output.scrollWidth > output.clientWidth || output.scrollHeight > output.clientHeight);
  }

  function measureFit() {
    if (viewportWidth === output.offsetWidth && viewportHeight === output.offsetHeight) return;
    const point = viewportWidth ? pointAt(center()) : {x: .5, y: .5};
    viewportWidth = output.offsetWidth;
    // Measure the available height without a zoomed stage's scrollbars.
    output.style.setProperty('--diagram-width', '1px');
    const widthScale = Math.min(1, Math.max(1, output.clientWidth - padding) / width);
    output.style.setProperty('--diagram-fit-height', `${height * widthScale + padding}px`);
    viewportHeight = output.offsetHeight;
    fittedScale = Math.min(widthScale, Math.max(1, output.clientHeight - padding) / height);
    draw(point, center());
  }

  function changeZoom(next, anchor = center()) {
    const point = pointAt(anchor);
    zoom = clamp(next, minZoom, maxZoom);
    draw(point, anchor);
  }

  smaller.addEventListener('click', () => changeZoom(zoom / zoomStep));
  larger.addEventListener('click', () => changeZoom(zoom * zoomStep));
  fit.addEventListener('click', () => {
    zoom = 1;
    draw({x: .5, y: .5}, center());
  });

  output.addEventListener('wheel', (event) => {
    if ((!event.ctrlKey && !event.metaKey) || !event.deltaY) return;
    event.preventDefault();
    const unit = [1, 16, output.clientHeight][event.deltaMode] || 1;
    changeZoom(zoom * Math.exp(-event.deltaY * unit / 250), {x: event.clientX, y: event.clientY});
  }, {passive: false});
  output.addEventListener('dblclick', (event) => {
    changeZoom(zoom * zoomStep, {x: event.clientX, y: event.clientY});
  });

  let drag;
  output.addEventListener('pointerdown', (event) => {
    if (event.pointerType !== 'mouse' || event.button !== 0 || !stage.contains(event.target) || !output.classList.contains('is-pannable')) return;
    event.preventDefault();
    output.focus({preventScroll: true});
    output.setPointerCapture(event.pointerId);
    output.classList.add('is-dragging');
    drag = {id: event.pointerId, x: event.clientX, y: event.clientY, left: output.scrollLeft, top: output.scrollTop};
  });
  output.addEventListener('pointermove', (event) => {
    if (drag?.id !== event.pointerId) return;
    output.scrollTo(drag.left + drag.x - event.clientX, drag.top + drag.y - event.clientY);
  });
  output.addEventListener('lostpointercapture', () => {
    drag = undefined;
    output.classList.remove('is-dragging');
  });

  measureFit();
  tools.hidden = false;
  new ResizeObserver(measureFit).observe(output, {box: 'border-box'});
}

(async () => {
  const mermaid = globalThis.mdToHTMLMermaid;
  const figures = document.querySelectorAll('.diagram');
  if (mermaid) mermaid.initialize({startOnLoad:false,suppressErrorRendering:true,securityLevel:'strict',htmlLabels:false,flowchart:{htmlLabels:false},sequence:{useMaxWidth:true},maxTextSize:50000,maxEdges:500});
  for (const [index, figure] of Array.from(figures).entries()) {
    const source = figure.querySelector('.mermaid-source').textContent;
    const status = figure.querySelector('.diagram-status');
    try {
      if (!mermaid) throw new Error('Diagram renderer is unavailable.');
      if (source.length > 50000 || /%%\s*\{|^\s*---\s*$/m.test(source)) throw new Error('Diagram configuration or size is not allowed.');
      const result = await mermaid.render(`md-to-html-diagram-${index}`, source);
      const output = figure.querySelector('.diagram-output');
      output.innerHTML = result.svg;
      const svg = output.querySelector('svg');
      if (!svg) throw new Error('Renderer did not return a diagram.');
      if (!svg.hasAttribute('aria-label') && !svg.querySelector('title')) {
        svg.setAttribute('role', 'img');
        svg.setAttribute('aria-label', `Diagram ${index + 1}`);
      }
      enableDiagramZoom(figure, output, svg);
      figure.querySelector('details').open = false;
    } catch (_) {
      status.textContent = 'Unable to render this diagram. Its source is shown below.';
      status.hidden = false;
      figure.querySelector('details').open = true;
    }
  }
})();
