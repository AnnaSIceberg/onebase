const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, 'managed.js'), 'utf8');
const start = source.indexOf('function obReloadCurrentManagedForm(');
const keepInstance = source.slice(start, source.indexOf('\nobManagedReady(', start));
const task = 'https://local.test/ui/document/task/123';
const validUntil = 9000;

function open({historyState, url = task, scope = 'form', token, reload = false, target}) {
  const attributes = new Map([
    ['data-ob-retain-instance', scope],
    ['data-ob-form-instance', token],
  ]);
  const form = {
    getAttribute: name => attributes.get(name),
    hasAttribute: name => Boolean(attributes.get(name)),
    setAttribute: (name, value) => attributes.set(name, value),
  };
  const history = {
    state: historyState,
    replaceState(value) { this.state = value; },
  };
  let reloading = false;
  const context = {
    URL, Date: {now: () => 1000}, form, reload, target,
    window: {history, location: {href: url, reload: () => { reloading = true; }}},
  };
  vm.runInNewContext(keepInstance + '\nobKeepFormInstance(form, reload);' +
    '\nif (target) obReloadCurrentManagedForm(form, target);', context);
  return {token: attributes.get('data-ob-form-instance'), state: history.state, reloading};
}

test('a same-card navigation from the handler requests a reload and keeps the instance', () => {
  const token = 'first.' + validUntil + '.signature';
  const first = open({token, target: '/ui/document/task/123', url: task + '?_ob_conceal=old'});
  assert.equal(first.reloading, true);
  const refreshed = open({historyState: first.state, reload: first.reloading,
    token: 'second.' + validUntil + '.signature'});
  assert.equal(refreshed.token, token);
  assert.equal(refreshed.state.obFormInstance.token, token);
});

test('another document, query, form without opt-in, or origin does not reload', () => {
  const token = 'first.' + validUntil + '.signature';
  for (const target of [task + '4', task + '?_form=different', task.replace('local.test', 'other.test')]) {
    assert.equal(open({token, target}).reloading, false);
  }
  assert.equal(open({token, target: task, scope: ''}).reloading, false);
});

test('new tabs and a change of signed form scope keep their own tokens', () => {
  const first = open({token: 'first.' + validUntil + '.signature'});
  const next = 'second.' + validUntil + '.signature';
  assert.equal(open({token: next}).token, next);
  assert.equal(open({historyState: first.state, scope: 'different', token: next, reload: true}).token, next);
});
