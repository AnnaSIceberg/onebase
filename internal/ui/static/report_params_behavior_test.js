const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('changing period visibility preserves both independent pairs and never submits', () => {
  const listeners = {};
  const flag = { type: 'checkbox', checked: false };
  const inputs = Object.fromEntries(Object.entries({ From: '2026-01-02', To: '2026-01-03', FromTime: '2026-09-02T11:22:33', ToTime: '2026-09-02T12:34:56' }).map(([name, value]) => [name, { name, value, disabled: false }]));
  const values = () => Object.fromEntries(Object.entries(inputs).map(([name, input]) => [name, input.value]));
  const original = values();
  let submits = 0;
  const form = { elements: { namedItem: name => name === 'ByHours' ? flag : inputs[name] }, submit: () => { submits++; } };
  const containers = [false, false, true, true].map((equals, index) => ({
    hidden: false,
    closest: () => form,
    getAttribute: () => JSON.stringify({ param: 'ByHours', equals }),
    querySelectorAll: () => [Object.values(inputs)[index]]
  }));
  const writeButton = { form, dataset: { obReportWriteEnabledBy: 'ByHours' }, disabled: true };
  const lookup = selector => selector === '[data-ob-report-write-enabled-by]' ? [writeButton] : containers;
  form.querySelectorAll = lookup;
  flag.form = form;
  const document = { readyState: 'complete', querySelectorAll: lookup, addEventListener: (name, fn) => { listeners[name] = fn; } };
  vm.runInNewContext(fs.readFileSync(__dirname + '/report_params.js', 'utf8'), { window: {}, document });
  assert.deepEqual(containers.map(c => c.hidden), [false, false, true, true]);
  assert.equal(writeButton.disabled, true);
  flag.checked = true;
  listeners.change({ target: flag });
  assert.equal(writeButton.disabled, false);
  assert.deepEqual(containers.map(c => c.hidden), [true, true, false, false]);
  flag.checked = false;
  listeners.change({ target: flag });
  assert.equal(writeButton.disabled, true);
  assert.deepEqual(containers.map(c => c.hidden), [false, false, true, true]);
  assert.deepEqual(values(), original);
  assert.equal(submits, 0);
  assert.ok(containers.every(c => !Object.hasOwn(c, 'disabled')));
  assert.ok(Object.values(inputs).every(c => c.disabled === false));
});


test('variant dates follow defaults until edited, including an explicit empty date', () => {
  const selector = '[data-ob-report-variant-defaults]';
  const attr = 'data-ob-report-variant-defaults';
  const listeners = {};
  const defaults = { '': '2026-12-02', OTK: '' };
  const makeDate = name => {
    const attrs = new Map([[attr, JSON.stringify(defaults)]]);
    return {
      name, value: defaults[''],
      hasAttribute: key => attrs.has(key),
      getAttribute: key => attrs.get(key),
      removeAttribute: key => attrs.delete(key)
    };
  };
  const implicit = makeDate('Implicit');
  const edited = makeDate('Edited');
  const cleared = makeDate('Cleared');
  const fields = [implicit, edited, cleared];
  const form = {
    matches: key => key === '[data-ob-report-params]',
    querySelectorAll: key => key === selector ? fields.filter(field => field.hasAttribute(attr)) : []
  };
  fields.forEach(field => { field.form = form; });
  const variant = { form, value: 'OTK', hasAttribute: key => key === 'data-ob-report-variant-submit' };
  const document = {
    readyState: 'complete',
    querySelectorAll: () => [],
    addEventListener(name, fn) { (listeners[name] ||= []).push(fn); }
  };
  vm.runInNewContext(fs.readFileSync(__dirname + '/report_params.js', 'utf8'), { window: {}, document });
  const fire = (name, event) => listeners[name].forEach(fn => fn(event));
  // User supplied the same date as the default. Clearing also means explicit input.
  fire('input', { target: edited });
  cleared.value = '';
  fire('change', { target: cleared });
  fire('change', { target: variant });
  assert.equal(implicit.value, '');
  assert.equal(edited.value, '2026-12-02');
  assert.equal(cleared.value, '');
  variant.value = '';
  fire('change', { target: variant });
  assert.equal(implicit.value, '2026-12-02');
  assert.equal(cleared.value, '');
  const formData = new Map(fields.map(field => [field.name, field.value]));
  fire('formdata', { target: form, formData });
  assert.deepEqual([...formData], [['Edited', '2026-12-02'], ['Cleared', '']]);
});
