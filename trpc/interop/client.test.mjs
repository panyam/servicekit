// Runs the pinned @trpc/client against the Go fixture server that
// TestInterop (../interop_test.go) starts. TRPC_URL is the HTTP base of
// server A, and TRPC_CONTROL is the fixture's control endpoint.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  createTRPCUntypedClient,
  createWSClient,
  httpBatchLink,
  httpBatchStreamLink,
  httpLink,
  wsLink,
  TRPCClientError,
} from '@trpc/client';
import superjson from 'superjson';

const base = process.env.TRPC_URL;
const control = process.env.TRPC_CONTROL;
assert.ok(base && control, 'TRPC_URL and TRPC_CONTROL must be set; run this through go test -run TestInterop');

const at = new Date(Date.UTC(2026, 0, 2, 3, 4, 5, 678));

async function waitFor(what, fn, ms = 5000) {
  const until = Date.now() + ms;
  while (!fn()) {
    if (Date.now() > until) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 10));
  }
}

const post = (path) => fetch(control + path, { method: 'POST' }).then((r) => r.text());

for (const [name, link] of [
  ['httpLink', httpLink],
  ['httpBatchLink', httpBatchLink],
  ['httpBatchStreamLink', httpBatchStreamLink],
]) {
  test(`${name}: queries, mutations, batches, errors and headers`, async () => {
    const urls = [];
    const client = createTRPCUntypedClient({
      links: [
        link({
          url: base + '/trpc',
          transformer: superjson,
          headers: { authorization: 'Bearer h1' },
          fetch: (url, init) => {
            urls.push(String(url));
            return fetch(url, init);
          },
        }),
      ],
    });

    const s = await client.query('get-session', { id: 'a' });
    assert.equal(s.id, 'a');
    assert.ok(s.createdAt instanceof Date, 'createdAt came back as a Date');
    assert.equal(s.createdAt.getTime(), at.getTime());

    const renamed = await client.mutation('rename', { id: 'a', name: 'n', at });
    assert.deepEqual(renamed, { id: 'a', name: 'n', at });
    assert.ok(renamed.at instanceof Date);

    urls.length = 0;
    const [x, y] = await Promise.all([
      client.query('get-session', { id: 'x' }),
      client.query('get-session', { id: 'y' }),
    ]);
    assert.deepEqual([x.id, y.id], ['x', 'y']);
    const [m1, m2] = await Promise.all([
      client.mutation('rename', { id: 'm1', name: 'one', at }),
      client.mutation('rename', { id: 'm2', name: 'two', at }),
    ]);
    assert.deepEqual([m1.name, m2.name], ['one', 'two']);
    if (name === 'httpLink') {
      assert.equal(urls.length, 4, 'httpLink sends each call alone');
    } else {
      assert.equal(urls.length, 2, `${name} batched each pair: ${urls.join(' ')}`);
      assert.match(urls[0], /get-session,get-session\?batch=1/);
    }

    await assert.rejects(client.query('get-session', { id: 'missing' }), (err) => {
      assert.ok(err instanceof TRPCClientError);
      assert.equal(err.message, 'no session');
      assert.equal(err.data.code, 'NOT_FOUND');
      assert.equal(err.data.httpStatus, 404);
      assert.equal(err.data.path, 'get-session');
      assert.equal(err.data.sessionId, 'missing');
      return true;
    });

    const [ok, bad] = await Promise.allSettled([
      client.query('get-session', { id: 'ok' }),
      client.query('get-session', { id: 'missing' }),
    ]);
    assert.equal(ok.value.id, 'ok');
    assert.equal(bad.reason.data.code, 'NOT_FOUND');

    const who = await client.query('whoami');
    assert.equal(who.auth, 'Bearer h1');
  });
}

test('wsLink: connectionParams, calls, and a subscription that resumes on a new server', async () => {
  const wsClient = createWSClient({
    url: async () => (await fetch(control + '/current')).text(),
    connectionParams: { token: 'p1' },
    retryDelayMs: () => 20,
  });
  const client = createTRPCUntypedClient({
    links: [wsLink({ client: wsClient, transformer: superjson })],
  });
  try {
    const who = await client.query('whoami');
    assert.equal(who.token, 'p1');

    const renamed = await client.mutation('rename', { id: 'w', name: 'ws', at });
    assert.deepEqual(renamed, { id: 'w', name: 'ws', at });

    await assert.rejects(client.query('get-session', { id: 'missing' }), (err) => {
      assert.equal(err.data.code, 'NOT_FOUND');
      assert.equal(err.data.sessionId, 'missing');
      return true;
    });

    const got = [];
    let started = 0;
    let failed;
    const sub = client.subscription('events', { stream: 's' }, {
      onStarted: () => started++,
      onData: (d) => got.push(d),
      onError: (e) => (failed = e),
    });
    await waitFor('the subscription to start', () => started === 1);
    for (const n of [1, 2, 3]) await post(`/publish?n=${n}`);
    await waitFor('e1..e3', () => got.length === 3);

    // Server A sends reconnect and shuts down, and e4 is published while
    // the client moves to server B and resubscribes with lastEventId e3.
    assert.equal(await post('/restart'), 'B');
    await waitFor('e4', () => got.length === 4);
    await post('/publish?n=5');
    await waitFor('e5', () => got.length === 5);
    await new Promise((r) => setTimeout(r, 100));

    assert.equal(failed, undefined);
    assert.deepEqual(got, [1, 2, 3, 4, 5].map((n) => ({ id: `e${n}`, data: { n } })));
    assert.equal(await (await fetch(control + '/last-subscriber')).text(), 'B');
    assert.equal(started, 1, 'the move to B is invisible to the subscriber');
    assert.equal(await (await fetch(control + '/old-conns')).text(), '0', 'server A drained its WebSocket connections');
    sub.unsubscribe();
  } finally {
    await wsClient.close();
  }
});

// The server sends started, the error, then stopped, as @trpc/server does
// (issue 94). wsLink ends the subscription on the error, and the extra
// stopped frame must not break the client.
test('wsLink: a subscription that fails after starting', async () => {
  const wsClient = createWSClient({ url: async () => (await fetch(control + '/current')).text() });
  const client = createTRPCUntypedClient({
    links: [wsLink({ client: wsClient, transformer: superjson })],
  });
  try {
    let started = 0;
    let failed;
    client.subscription('fails', {}, {
      onStarted: () => started++,
      onError: (e) => (failed = e),
    });
    await waitFor('the error', () => failed !== undefined);
    assert.equal(started, 1);
    assert.ok(failed instanceof TRPCClientError);
    assert.equal(failed.data.code, 'NOT_FOUND');
    assert.equal(failed.message, 'no stream');

    const who = await client.query('whoami');
    assert.equal(who.auth, '');
  } finally {
    await wsClient.close();
  }
});
