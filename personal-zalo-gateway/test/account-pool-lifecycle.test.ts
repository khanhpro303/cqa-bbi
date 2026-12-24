import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import { GatewayStore } from '../src/store/file-store.js';
import { ZaloAccountPool } from '../src/zalo/account-pool.js';

const { Zalo } = createRequire(import.meta.url)('zca-js');
const session = { cookie: [], imei: 'lifecycle-device', userAgent: 'lifecycle-agent' };

class LifecycleListener extends EventEmitter {
  retryOnClose?: boolean;
  stopped = 0;

  start(options: { retryOnClose: boolean }) { this.retryOnClose = options.retryOnClose; }
  requestOldMessages() {}
  stop() { this.stopped++; }

  async close(code: number) {
    for (const callback of this.rawListeners('closed')) {
      await callback.call(this, code, 'lifecycle test');
    }
  }
}

function api(ownId: string, listener = new LifecycleListener()) {
  return {
    listener,
    getOwnId: async () => ownId,
    getUserInfo: async () => ({}),
    getGroupInfo: async () => ({ gridInfoMap: {} }),
    sendMessage: async () => ({}),
  };
}

async function fixture(t: TestContext) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-lifecycle-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'lifecycle-tenant', channelId: 'lifecycle-channel',
    importEndpoint: 'http://localhost/internal/import', importSecret: 'lifecycle-secret',
  });
  await store.setAccountRuntime(account.id, { sessionData: session });
  return { account, store, pool: new ZaloAccountPool(store) };
}

test('deduplicates concurrent reconnect and QR login attempts', async (t) => {
  const { account, pool, store } = await fixture(t);
  let finishReconnect!: (value: unknown) => void;
  let finishQR!: (value: unknown) => void;
  const reconnectPending = new Promise((resolve) => { finishReconnect = resolve; });
  const qrPending = new Promise((resolve) => { finishQR = resolve; });
  const login = t.mock.method(Zalo.prototype, 'login', () => reconnectPending);
  const loginQR = t.mock.method(Zalo.prototype, 'loginQR', () => qrPending);

  const reconnectOne = pool.reconnect(account.id, session);
  const reconnectTwo = pool.reconnect(account.id, session);
  assert.strictEqual(reconnectOne, reconnectTwo);
  finishReconnect(api('10001'));
  await reconnectOne;
  assert.equal(login.mock.callCount(), 1);

  const qrOne = pool.loginQR(account.id);
  const qrTwo = pool.loginQR(account.id);
  assert.strictEqual(qrOne, qrTwo);
  finishQR(api('10001'));
  await qrOne;
  assert.equal(loginQR.mock.callCount(), 1);
  assert.equal((await store.getAccount(account.id))?.zaloUid, '10001');
});

test('rejects a QR scanned by another Zalo account without recoding the binding', async (t) => {
  const { account, pool, store } = await fixture(t);
  const originalListener = new LifecycleListener();
  const wrongListener = new LifecycleListener();
  t.mock.method(Zalo.prototype, 'login', async () => api('10001', originalListener));
  t.mock.method(Zalo.prototype, 'loginQR', async () => api('20002', wrongListener));

  await pool.reconnect(account.id, session);
  await pool.loginQR(account.id);

  const saved = await store.getAccount(account.id);
  assert.equal(saved?.zaloUid, '10001');
  assert.equal(saved?.accountExternalId, '10001');
  assert.equal(saved?.status, 'qr_pending');
  assert.equal(saved?.lastError, 'account_identity_mismatch');
  assert.equal(saved?.sessionData, undefined);
  assert.equal(wrongListener.stopped, 1);
});

test('a newer QR login fences a stale reconnect completion', async (t) => {
  const { account, pool, store } = await fixture(t);
  let finishReconnect!: (value: unknown) => void;
  const reconnectPending = new Promise((resolve) => { finishReconnect = resolve; });
  t.mock.method(Zalo.prototype, 'login', () => reconnectPending);
  t.mock.method(Zalo.prototype, 'loginQR', async () => api('20002'));

  const reconnect = pool.reconnect(account.id, session);
  await pool.loginQR(account.id);
  finishReconnect(api('stale-account'));
  await reconnect;

  const saved = await store.getAccount(account.id);
  assert.equal(saved?.zaloUid, '20002');
  assert.equal(saved?.status, 'connected');
});

test('refreshes the connected account avatar without a new login and retries after a profile error', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { account, pool, store } = await fixture(t);
  const listener = new LifecycleListener();
  const connectedApi = api('10001', listener);
  let avatar = 'https://example.test/original.jpg';
  let globalId: string | undefined;
  let failProfile = false;
  const profileLookup = t.mock.method(connectedApi, 'getUserInfo', async () => {
    if (failProfile) throw new Error('profile temporarily unavailable');
    return { changed_profiles: { '10001_0': { avatar, globalId } } };
  });
  const login = t.mock.method(Zalo.prototype, 'login', async () => connectedApi);
  await pool.reconnect(account.id, session);
  listener.emit('connected');
  const initial = await store.getAccount(account.id);
  assert.equal(initial?.avatarUrl, avatar);

  failProfile = true;
  t.mock.timers.tick(5 * 60_000);
  await new Promise(setImmediate);
  assert.equal(profileLookup.mock.callCount(), 2);
  assert.equal((await store.getAccount(account.id))?.avatarUrl, avatar);

  failProfile = false;
  avatar = 'https://example.test/updated.jpg';
  globalId = 'GLOBALACCOUNT10001';
  const saveProfile = store.setAccountProfile.bind(store);
  let notifySaved!: () => void;
  const saved = new Promise<void>((resolve) => { notifySaved = resolve; });
  t.mock.method(store, 'setAccountProfile', async (...args: Parameters<typeof saveProfile>) => {
    await saveProfile(...args);
    notifySaved();
  });
  t.mock.timers.tick(5 * 60_000);
  await saved;

  const updated = await store.getAccount(account.id);
  assert.equal(updated?.avatarUrl, avatar);
  assert.equal(updated?.zaloGlobalId, globalId);
  assert.equal(updated?.updatedAt, initial?.updatedAt);
  assert.equal(updated?.status, 'connected');
  assert.equal(login.mock.callCount(), 1);
  assert.equal(listener.stopped, 0);

  await listener.close(1008);
  t.mock.timers.tick(5 * 60_000);
  assert.equal(profileLookup.mock.callCount(), 3);
});

test('a profile request from a replaced connection cannot overwrite the new connection avatar', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { account, pool, store } = await fixture(t);
  const original = api('10001');
  let finishProfile!: (value: unknown) => void;
  const pendingProfile = new Promise((resolve) => { finishProfile = resolve; });
  const getUserInfo = t.mock.method(original, 'getUserInfo', async () =>
    getUserInfo.mock.callCount() > 1 ? pendingProfile : {});
  const replacement = api('10001');
  const newAvatar = 'https://example.test/current.jpg';
  t.mock.method(replacement, 'getUserInfo', async () => ({ changed_profiles: { '10001': { avatar: newAvatar } } }));
  t.mock.method(Zalo.prototype, 'login', async () => original);
  t.mock.method(Zalo.prototype, 'loginQR', async () => replacement);
  const saveProfile = t.mock.method(store, 'setAccountProfile');

  await pool.reconnect(account.id, session);
  original.listener.emit('connected');
  t.mock.timers.tick(5 * 60_000);
  assert.equal(getUserInfo.mock.callCount(), 2);

  await pool.loginQR(account.id);
  const current = await store.getAccount(account.id);
  const getAccount = t.mock.method(store, 'getAccount', async () => current);
  finishProfile({ changed_profiles: { '10001': { avatar: 'https://example.test/stale.jpg' } } });
  await getUserInfo.mock.calls[1].result;
  await new Promise(setImmediate);
  getAccount.mock.restore();
  assert.equal(saveProfile.mock.callCount(), 0);
  assert.equal((await store.getAccount(account.id))?.avatarUrl, newAvatar);
});

test('manual reconnect cancels scheduled reconnect and owns retry policy', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { account, pool } = await fixture(t);
  const firstListener = new LifecycleListener();
  const secondListener = new LifecycleListener();
  let calls = 0;
  const login = t.mock.method(Zalo.prototype, 'login', async () =>
    ++calls === 1 ? api('30003', firstListener) : api('30003', secondListener));

  await pool.reconnect(account.id, session);
  assert.equal(firstListener.retryOnClose, false);
  firstListener.emit('connected');
  await firstListener.close(1006);
  assert.equal((await pool.healthSnapshot()).scheduledReconnects, 1);

  await pool.reconnect(account.id, session);
  assert.equal((await pool.healthSnapshot()).scheduledReconnects, 0);
  t.mock.timers.tick(30_000);
  await Promise.resolve();
  assert.equal(login.mock.callCount(), 2);
});

test('non-retryable close requires QR and shutdown stops active listeners', async (t) => {
  const { account, pool, store } = await fixture(t);
  const listener = new LifecycleListener();
  t.mock.method(Zalo.prototype, 'login', async () => api('40004', listener));
  await pool.reconnect(account.id, session);

  await listener.close(1008);
  assert.equal((await store.getAccount(account.id))?.status, 'qr_pending');
  assert.equal((await pool.healthSnapshot()).scheduledReconnects, 0);

  await pool.shutdown(100);
  assert.equal(listener.stopped, 1);
  assert.equal((await pool.healthSnapshot()).shuttingDown, true);
});

test('failed saved session is cleared so restart does not loop login', async (t) => {
  const { account, pool, store } = await fixture(t);
  const login = t.mock.method(Zalo.prototype, 'login', async () => {
    throw new Error('saved session rejected');
  });

  await pool.reconnect(account.id, session);
  assert.equal((await store.getAccount(account.id))?.sessionData, undefined);
  await new ZaloAccountPool(store).bootstrapReconnects();
  assert.equal(login.mock.callCount(), 1);
});

test('declined QR clears the attempt and allows a fresh manual QR', async (t) => {
  const { account, pool, store } = await fixture(t);
  const loginQR = t.mock.method(Zalo.prototype, 'loginQR', async (_options: unknown, callback: (event: unknown) => Promise<void>) => {
    await callback({ type: 0, data: { image: 'temporary-qr' } });
    await callback({ type: 3, actions: { abort() {} } });
    throw new Error('QR declined');
  });

  await pool.loginQR(account.id);
  const declined = await store.getAccount(account.id);
  assert.equal(declined?.lastError, 'qr_declined');
  assert.equal(declined?.qrImage, '');
  assert.equal(declined?.sessionData, undefined);

  await pool.loginQR(account.id);
  assert.equal(loginQR.mock.callCount(), 2);
});
