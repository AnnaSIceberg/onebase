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
  const lookup = selector => {
    if (selector === '[data-ob-report-write-enabled-by]') return [writeButton];
    if (selector === '[data-report-param-visible]') return containers;
    return [];
  };
  form.querySelectorAll = lookup;
  flag.form = form;
  const document = { readyState: 'complete', getElementById: () => null, querySelectorAll: lookup, addEventListener: (name, fn) => { listeners[name] = fn; } };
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
    getElementById: () => null,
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


test('remembered report parameters reopen for the same account and respect explicit or unavailable values', () => {
  const script = fs.readFileSync(__dirname + '/report_params.js', 'utf8');
  const storage = new Map();
  function open(account, search = '', addFormerBranch = true) {
    const listeners = {};
    const fields = {
      NewMode: {type: 'checkbox', checked: false},
      Start: {type: 'hidden', value: '2026-10-01'},
      End: {type: 'hidden', value: '2026-10-31'},
      Branch: {type: 'select-one', value: 'current', options: [{value: 'current'}]}
    };
    if (addFormerBranch) fields.Branch.options.push({value: 'former'});
    const caption = {textContent: ''};
    const button = {dataset: {emptyLabel: 'Выбор периода'}, querySelector: () => caption};
    const period = {querySelector: selector => ({
      '[data-ob-report-period-start]': fields.Start,
      '[data-ob-report-period-end]': fields.End,
      '[data-ob-report-period-button]': button
    }[selector])};
    const form = {
      dataset: {obReportParamMemory: JSON.stringify({key: 'advertising/' + account, fields: Object.keys(fields)})},
      elements: {namedItem: name => fields[name]},
      querySelector: () => period,
      addEventListener: (name, fn) => { listeners[name] = fn; }
    };
    const write = {form, dataset: {obReportWriteEnabledBy: 'NewMode'}, disabled: true};
    const document = {
      readyState: 'complete',
      getElementById: () => null,
      querySelectorAll: selector => ({
        'form[data-ob-report-param-memory]': [form],
        '[data-ob-report-write-enabled-by]': [write]
      }[selector] || []),
      addEventListener() {}
    };
    const window = {location: {search}, localStorage: {getItem: key => storage.get(key), setItem: (key, value) => storage.set(key, value)}};
    vm.runInNewContext(script, {window, document, URLSearchParams});
    return {fields, save: listeners.change, write, caption};
  }
  const first = open('first');
  assert.equal(first.write.disabled, true);
  first.fields.NewMode.checked = true;
  first.fields.Start.value = '2026-11-01';
  first.fields.End.value = '2026-11-30';
  first.fields.Branch.value = 'former';
  first.save();
  const next = open('first');
  assert.equal(next.write.disabled, false);
  assert.equal(next.fields.Branch.value, 'former');
  assert.equal(next.caption.textContent, '2026-11-01 — 2026-11-30');
  assert.equal(open('first', '?Start=2026-10-01').fields.Start.value, '2026-10-01');
  assert.equal(open('first', '', false).fields.Branch.value, 'current');
  assert.equal(open('other').write.disabled, true);
});

test('exclusive report flags keep the latest selection and allow clearing both', () => {
  const changeHandlers = [];
  const controls = Object.fromEntries(['OnlyConstruction', 'ExceptConstruction', 'OnlySales'].map(name => [
    name, { name, type: 'checkbox', checked: false }
  ]));
  const form = {
    dataset: { obReportExclusive: JSON.stringify([['OnlyConstruction', 'ExceptConstruction']]) },
    elements: { namedItem: name => controls[name] },
    querySelectorAll: () => []
  };
  Object.values(controls).forEach(control => { control.form = form; });
  const document = {
    readyState: 'complete',
    getElementById: () => null,
    querySelectorAll: () => [],
    addEventListener(name, fn) { if (name === 'change') changeHandlers.push(fn); }
  };
  vm.runInNewContext(fs.readFileSync(__dirname + '/report_params.js', 'utf8'), { window: {}, document });
  const change = (name, checked) => {
    controls[name].checked = checked;
    changeHandlers.forEach(fn => fn({ target: controls[name] }));
    return Object.values(controls).map(control => control.checked);
  };
  assert.deepEqual(change('OnlySales', true), [false, false, true]);
  assert.deepEqual(change('OnlyConstruction', true), [true, false, true]);
  assert.deepEqual(change('ExceptConstruction', true), [false, true, true]);
  assert.deepEqual(change('OnlyConstruction', true), [true, false, true]);
  assert.deepEqual(change('OnlyConstruction', false), [false, false, true]);
});
