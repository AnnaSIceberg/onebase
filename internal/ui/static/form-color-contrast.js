(() => {
  const marker = document.getElementById('ob-form-color-contrast');
  const factor = Number(marker?.dataset.factor);
  if (!Number.isFinite(factor) || factor <= 1) return;

  // Use the browser's CSS parser for hex, rgb(a) and named colours.
  // No drawing or style/layout reads are needed.
  const parser = document.createElement('canvas').getContext('2d');
  if (!parser) return;
  const colors = new Map();
  function contrast(source) {
    source = source.trim();
    if (!source) return '';
    if (colors.has(source)) return colors.get(source);
    parser.fillStyle = 'transparent';
    parser.fillStyle = source;
    const color = parser.fillStyle;
    const channels = color.startsWith('#')
      ? [1, 3, 5].map(offset => parseInt(color.slice(offset, offset + 2), 16))
      : color.slice(color.indexOf('(') + 1, -1).split(',').map(Number);
    const rgb = channels.slice(0, 3).map(channel => Math.max(0, 255 - (255 - channel) * factor));
    const adjusted = `rgba(${rgb.join(',')},${channels[3] ?? 1})`;
    colors.set(source, adjusted);
    return adjusted;
  }

  const form = document.getElementById('main-form');
  if (form) form.style.setProperty('--ob-contrast-standard-border', contrast('#e2e8f0'));
  const sources = [
    ['[style*="--ob-form-panel-background:"]', '--ob-form-panel-background', '--ob-contrast-panel-background'],
    ['.ob-field-border', '--ob-field-border', '--ob-contrast-field-border'],
    ['.ob-th-bg', '--ob-th-bg', '--ob-contrast-th-bg'],
    ['.ob-th-border', '--ob-th-border', '--ob-contrast-th-border'],
  ];
  for (const [selector, from, to] of sources) {
    for (const element of document.querySelectorAll(selector)) {
      element.style.setProperty(to, contrast(element.style.getPropertyValue(from)));
    }
  }
})();
