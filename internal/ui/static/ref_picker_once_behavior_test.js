const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const ui = fs.readFileSync('static/ui.js', 'utf8');
const managed = fs.readFileSync('static/managed.js', 'utf8');
function slice(src, from, to) {
  const start = src.indexOf(from);
  const end = src.indexOf(to, start + from.length);
  if (start < 0 || end < 0) throw new Error('block is absent: ' + from);
  return src.slice(start, end);
}

// Реальные делегаты document из ui.js: делегат списка и делегат формы. Оба
// ловят щелчок по 🔍; до правки один щелчок открывал окно выбора дважды, и
// второе открытие отменяло запрос первого.
function runtime() {
  const handlers = [];
  const fields = { 'ref-Дом': { id: 'ref-Дом' } };
  const document = {
    addEventListener(type, fn) { if (type === 'click') handlers.push(fn); },
    querySelectorAll() { return []; },
    getElementById(id) { return fields[id] || null; },
  };
  const opened = [];
  const sandbox = {
    window: {}, document, console,
    openRefPicker(target) { opened.push(target); },
    obClosestSelect(btn) { return btn.select; },
    obReady() {},
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(slice(ui, '// BEGIN onebase-ref-picker-claim', '// END onebase-ref-picker-claim'), sandbox);
  vm.runInContext(slice(ui, 'function obInitListDelegates() {', '\nfunction ') + '\nobInitListDelegates();', sandbox);
  vm.runInContext(slice(ui, 'function obInitFormDelegates() {', '\nfunction ') + '\nobInitFormDelegates();', sandbox);
  return { handlers, opened };
}

function click(button) {
  const target = {
    closest(selector) {
      if (selector === '[data-ob-ref-picker]' && button.attr) return button;
      if (selector === '[data-ob-ref-picker-self]' && button.self) return button;
      return null;
    },
  };
  return { target, preventDefault() {}, stopPropagation() {} };
}

for (const [name, button] of [
  ['автоформа: id поля', { attr: 'ref-Дом', getAttribute(k) { return k === 'data-ob-ref-picker' ? 'ref-Дом' : null; } }],
  ['управляемая форма: closest', { attr: 'closest', select: { id: 'sel' }, getAttribute(k) { return k === 'data-ob-ref-picker' ? 'closest' : null; } }],
]) {
  test(`один щелчок по 🔍 открывает окно выбора один раз (${name})`, () => {
    const env = runtime();
    assert.ok(env.handlers.length >= 2, 'оба делегата повешены на document');
    const ev = click(button);
    for (const h of env.handlers) h(ev);
    assert.equal(env.opened.length, 1);
    assert.ok(env.opened[0] && typeof env.opened[0] === 'object', 'открыто окно для найденного поля, а не для строки адреса');
    const again = click(button);
    for (const h of env.handlers) h(again);
    assert.equal(env.opened.length, 2, 'следующий щелчок открывает окно снова');
  });
}

test('делегат управляемой формы тоже берёт отметку щелчка', () => {
  const branch = slice(managed, "if (btn.hasAttribute('data-ob-ref-picker')) {", "if (btn.hasAttribute('data-ob-ref-current')) {");
  assert.match(branch, /obOpenRefPickerOnce\(e, pickSel\)/);
});

test('выбор из открытого окна не меняет поле, которое было заблокировано ответом формы', () => {
  const block = slice(ui, '  function selectItem(item) {', '  var pickerRequests = Object.create(null);');
  const select = new Function('window', 'sel', 'closePicker', 'obChoiceSelectIsLive', block + '\nreturn selectItem;');
  for (const disabledFieldset of [false, true]) {
    const field = {
      value: 'Старый филиал',
      disabled: !disabledFieldset,
      hasAttribute() { return false; },
      closest(selector) { return selector === 'fieldset[disabled]' && disabledFieldset ? {} : null; },
      dispatchEvent() { assert.fail('Изменение заблокированного поля отправлено'); },
    };
    const window = {_rpTarget: field};
    let closed = false;
    const selectItem = select(window, field, () => { closed = true; }, () => true);
    assert.equal(selectItem({getAttribute: () => 'Новый филиал'}), false);
    assert.equal(field.value, 'Старый филиал');
    assert.equal(closed, true);
  }
});

test('после выбора защищена только точка щелчка, без перехвата клавиатуры и раскрытия группы', () => {
  const events = {}, hits = [], timers = [];
  let choose, accepted = true, closed = 0, expanded = 0;
  const modal = { isConnected: true };
  const sandbox = {
    modal,
    document: {
      getElementById() { return { addEventListener(_, fn) { choose = fn; } }; },
      createElement() {
        return {
          style: {}, setAttribute() {},
          addEventListener(name, fn) { events[name] = fn; },
          remove() { this.removed = true; },
        };
      },
      body: { appendChild(el) { hits.push(el); } },
    },
    setTimeout(fn, ms) { timers.push({ fn, ms }); },
    selectItem() { return accepted; },
    closePicker() { closed++; modal.isConnected = false; },
    togglePickerFolder() { expanded++; },
  };
  vm.runInNewContext(slice(ui, 'function obRefPickerCatchSecondPress(', 'function openRefPicker(') +
    slice(ui, "document.getElementById('_rp-list').addEventListener('click'", 'var createBtn ='), sandbox);
  function pick(detail, folder = false) {
    modal.isConnected = true;
    const item = { getAttribute() { return folder ? '1' : null; } };
    choose({ button: 0, detail, clientX: 24, clientY: 41,
      target: { closest(sel) { return sel === '._rp-item' ? item : null; } } });
  }
  pick(1, true);
  pick(0);
  accepted = false;
  pick(1);
  assert.equal(expanded, 1);
  assert.equal(closed, 1);
  assert.equal(hits.length, 0);
  accepted = true;
  pick(1);
  assert.equal(closed, 2);
  assert.equal(hits.length, 1);
  assert.equal(hits[0].style.left, '20px');
  assert.equal(hits[0].style.top, '37px');
  assert.match(hits[0].style.cssText, /width:9px;height:9px/);
  let prevented = 0, stopped = 0;
  const second = { preventDefault() { prevented++; }, stopPropagation() { stopped++; } };
  events.mousedown(second);
  events.click(second);
  assert.equal(prevented, 2);
  assert.equal(stopped, 2);
  assert.equal(hits[0].removed, true);
  pick(1);
  assert.equal(timers[1].ms, 500);
  timers[1].fn();
  assert.equal(hits[1].removed, true);

  // Ответ управляемой формы заблокировал поле. selectItem закрывает
  // список самостоятельно и отклоняет запись.
  sandbox.selectItem = () => { sandbox.closePicker(); return false; };
  pick(1);
  assert.equal(closed, 4);
  assert.equal(hits.length, 3);
  assert.equal(modal.isConnected, false);
});
