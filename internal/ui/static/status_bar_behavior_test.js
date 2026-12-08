const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const ui = fs.readFileSync(path.join(__dirname, 'ui.js'), 'utf8');
const source = ui.match(/\/\/ BEGIN onebase-status-bar[\s\S]*?\/\/ END onebase-status-bar/)[0];

function element(tag) {
  const attributes = new Map();
  return {
    children: [],
    style: {setProperty() {}},
    classList: {toggle() {}},
    appendChild(child) { this.children.push(child); },
    set textContent(text) { this.text = text; this.children = []; },
    get textContent() { return this.text || ''; },
    setAttribute(name, value) { attributes.set(name, value); },
    getAttribute(name) { return attributes.get(name); },
    removeAttribute(name) { attributes.delete(name); },
    addEventListener(name, fn) { this[name] = fn; },
    querySelectorAll(selector) { return this.children.filter(child => child.tag === selector); },
    closest() { return this; },
    tag,
  };
}

function statusBar() {
  const requests = [];
  const document = {
    hidden: false,
    readyState: 'complete',
    head: element('head'),
    body: element('body'),
    documentElement: element('html'),
    createElement: element,
    querySelector() { return {getAttribute: () => '3'}; },
    getElementById() { return null; },
    addEventListener(name, fn) { this[name] = fn; },
  };
  const window = {dispatchEvent() {}, addEventListener(name, fn) { this[name] = fn; }};
  window.top = window;
  vm.runInNewContext(source, {
    document, window, obCheckSessionResponse: () => true,
    setTimeout() {}, clearTimeout() {},
    fetch(url, opts) {
      assert.equal(url, '/ui/_status-bar');
      return new Promise(resolve => requests.push({method: opts.method, body: opts.body, resolve}));
    },
  });
  const [, note, right, buttons] = document.body.children[0].children;
  return {document, window, note, right, buttons, requests};
}

const ready = {visible: true, right: 'На линии', buttons: [{name: 'dnd'}]};
const paused = {visible: true, right: 'Не беспокоить', buttons: [{name: 'ready'}]};

async function respond(request, state) {
  request.resolve({status: 200, json: async () => state});
  await new Promise(resolve => setImmediate(resolve));
}

test('a read started before clicking cannot overwrite the result of the action', async () => {
  const {document, note, right, buttons, requests} = statusBar();
  await respond(requests[0], ready);
  document.visibilitychange();
  buttons.click({target: buttons.children[0]});
  assert.equal(requests[2].method, 'POST');
  assert.equal(requests[2].body, 'button=dnd');

  await respond(requests[2], {...paused, message: 'Статус изменён'});
  await respond(requests[1], ready);
  assert.equal(right.textContent, paused.right);
  assert.equal(note.textContent, 'Статус изменён');
  assert.equal(buttons.children[0].getAttribute('data-ob-sb-button'), 'ready');
  assert.equal(buttons.children[0].disabled, false);

  document.visibilitychange();
  assert.equal(requests[3].method, 'GET');
  await respond(requests[3], {...paused, right: 'Перерыв'});
  assert.equal(right.textContent, 'Перерыв');
});

test('returning to the tab during an outstanding read starts no duplicate request', async () => {
  const {document, right, requests} = statusBar();
  document.visibilitychange();
  document.visibilitychange();
  assert.equal(requests.length, 1);
  await respond(requests[0], ready);

  document.visibilitychange();
  assert.equal(requests.length, 2);
  assert.equal(right.textContent, ready.right);
});

test('a confirmed background change refreshes immediately and supersedes a stale read', async () => {
  const {document, window, right, requests} = statusBar();
  await respond(requests[0], paused);
  document.visibilitychange();
  window['onebase:ui.обновитьСтрокуСостояния']();
  assert.equal(requests.length, 2);
  await respond(requests[1], {...paused, right: 'Устаревший статус'});
  assert.equal(right.textContent, paused.right);
  assert.equal(requests.length, 3);
  await respond(requests[2], ready);
  assert.equal(right.textContent, ready.right);
});
