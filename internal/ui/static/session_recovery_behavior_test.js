const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');

const source = fs.readFileSync('static/ui.js', 'utf8');
const sessionStart = source.indexOf('var obMessagesRequest = null;');
const sessionEnd = source.indexOf('\n(function () {', sessionStart);
const streamStart = source.indexOf('  var sseOpened = false;');
const streamEnd = source.indexOf('  // Вкладочная оболочка', streamStart);
assert.ok(sessionStart >= 0 && sessionEnd > sessionStart && streamStart >= 0);
assert.ok(streamEnd > streamStart);
const recovery = source.slice(sessionStart, sessionEnd) +
  source.slice(streamStart, streamEnd);

function fixture(fetchResponse, pathname = '/ui', host) {
  const calls = [];
  const navigations = [];
  const streams = [];
  const timers = [];
  class EventSource {
    static CLOSED = 2;
    static CONNECTING = 0;
    constructor(url) {
      this.url = url;
      this.readyState = EventSource.CONNECTING;
      this.closeCalls = 0;
      streams.push(this);
    }
    close() {
      this.closeCalls++;
      this.readyState = EventSource.CLOSED;
    }
  }
  const context = vm.createContext({
    EventSource,
    obShellId: () => 'qa-shell',
    window: {
      __obEmbedded: !!host, top: host,
      location: { pathname, replace: url => navigations.push(url) },
    },
    fetch(url, options) {
      calls.push({url, options});
      return fetchResponse();
    },
    setTimeout(callback, delay) {
      timers.push({callback, delay});
      return timers.length;
    }
  });
  vm.runInContext(recovery, context);
  return {context, calls, navigations, streams, timers};
}

function response(status, data = {messages: []}) {
  return {status, ok: status >= 200 && status < 300, json: async () => data};
}

test('message poll redirects once on 401, closes the stream and stops requests', async () => {
  const f = fixture(() => Promise.resolve(response(401)));
  f.context.connect();
  const first = f.context.obFetchMessages();
  assert.equal(first, f.context.obFetchMessages());
  assert.equal(await first, null);
  assert.deepEqual(f.navigations, ['/login']);
  assert.equal(f.streams[0].closeCalls, 1);
  assert.equal(await f.context.obFetchMessages(), null);
  assert.equal(f.calls.length, 1);
  assert.equal(f.calls[0].url, '/ui/messages');
  assert.equal(f.calls[0].options.cache, 'no-store');
});

test('terminal SSE error confirms 401 even between message polls', async () => {
  const f = fixture(() => Promise.resolve(response(401)));
  f.context.connect();
  const stream = f.streams[0];
  stream.readyState = 2;
  stream.onerror();
  assert.equal(await f.context.obFetchMessages(), null);
  assert.deepEqual(f.navigations, ['/login']);
  assert.equal(f.calls.length, 1);
  assert.equal(f.timers.length, 1);
  f.timers[0].callback();
  assert.equal(f.streams.length, 1);
});

test('terminal SSE response has one delayed reconnect while a session is valid', async () => {
  const f = fixture(() => Promise.resolve(response(200)));
  f.context.connect();
  const stream = f.streams[0];
  assert.equal(stream.url, '/ui/events?shell=qa-shell&resume_protocol=1');
  stream.readyState = 2;
  stream.onerror();
  stream.onerror();
  await f.context.obFetchMessages();
  assert.equal(f.calls.length, 1);
  assert.deepEqual(f.navigations, []);
  assert.equal(f.timers.length, 1);
  assert.ok(f.timers[0].delay >= 1000 && f.timers[0].delay < 1250);
  f.timers[0].callback();
  assert.equal(f.streams.length, 2);
});

test('a document outside /ui stays in place on an unauthorized message poll', async () => {
  const f = fixture(() => Promise.resolve(response(401)), '/standalone');
  f.context.connect();
  const stream = f.streams[0];
  stream.readyState = 2;
  await stream.onerror();
  assert.equal(f.calls.length, 0);
  assert.equal(await f.context.obFetchMessages(), null);
  assert.deepEqual(f.navigations, []);
  assert.equal(stream.closeCalls, 1);
  assert.equal(f.timers.length, 1);
});

test('network failure keeps the existing reconnect and does not open login', async () => {
  const f = fixture(() => Promise.reject(new Error('offline')));
  f.context.connect();
  f.streams[0].onerror();
  assert.equal(await f.context.obFetchMessages(), null);
  assert.deepEqual(f.navigations, []);
  assert.equal(f.timers.length, 1);
  f.timers[0].callback();
  assert.equal(f.streams.length, 2);
});

test('503 and malformed JSON leave polling active without redirecting', async () => {
  const replies = [response(503), {...response(200), json: async () => { throw new Error('bad JSON'); }}, response(200)];
  const f = fixture(() => Promise.resolve(replies.shift()));
  assert.equal(await f.context.obFetchMessages(), null);
  assert.equal(await f.context.obFetchMessages(), null);
  assert.deepEqual(await f.context.obFetchMessages(), {messages: []});
  assert.equal(f.calls.length, 3);
  assert.deepEqual(f.navigations, []);
});

test('401 in an embedded form stops the shell stream and navigates the shell once', async () => {
  const shellNavigations = [];
  let closed = 0;
  const host = {
    location: { pathname: '/ui/app', replace: url => shellNavigations.push(url) },
    __obEvents: { close() { closed++; } },
  };
  const makeFrame = () => fixture(() => Promise.resolve(response(401)), '/ui/document/Test/1', host);
  const a = makeFrame();
  const b = makeFrame();
  await Promise.all([a.context.obFetchMessages(), b.context.obFetchMessages()]);
  assert.deepEqual(shellNavigations, ['/login']);
  assert.deepEqual(a.navigations, []);
  assert.deepEqual(b.navigations, []);
  assert.equal(closed, 1);
  assert.equal(host.__obEvents, null);
});

test('an embedded form leaves a host outside the application in place', async () => {
  const host = { location: { pathname: '/portal', replace() { assert.fail('host navigation'); } } };
  const f = fixture(() => Promise.resolve(response(401)), '/ui/document/Test/1', host);
  assert.equal(await f.context.obFetchMessages(), null);
  assert.deepEqual(f.navigations, ['/login']);
});
