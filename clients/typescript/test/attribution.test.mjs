import assert from 'node:assert/strict'
import test from 'node:test'
import { BeaconAttribution } from '@luminyra/beacon'

const code = 'abcdefghijklmnopqrstuv'
const url = 'https://site.test/?bc=' + code
function cache() {
  const data = new Map()
  return { storage: {
    getItem: key => data.get(key) ?? null,
    setItem: (key, value) => data.set(key, value),
    removeItem: key => data.delete(key),
  }, key: 'site/dev/profile' }
}

test('default deny skips storage, URL parsing, binding and anonymous events', async () => {
  const tracker = new BeaconAttribution({}, { cache: { storage: {}, key: 'key' } })
  assert.equal(tracker.capture('invalid'), false)
  assert.equal(await tracker.track('open'), false)
  assert.equal(await tracker.bind(), false)
})

test('valid single touch survives navigation only during TTL', async t => {
  t.mock.timers.enable({ apis: ['Date'], now: 1000 })
  const options = { cache: cache(), ttlMs: 100 }
  const first = new BeaconAttribution({}, options)
  first.setConsent(true)
  assert.equal(first.capture(url + '&bc=' + code), false)
  assert.equal(first.capture(url.slice(0, -1)), false)
  assert.equal(first.capture(url), true)
  const next = new BeaconAttribution({
    track: data => assert.deepEqual(data, { touch: code, event: 'open', platform: 'web' }),
    bind: touch => assert.equal(touch, code),
  }, options)
  next.setConsent(true)
  assert.equal(await next.track('open'), true)
  assert.equal(await next.bind(), true)
  t.mock.timers.tick(100)
  assert.equal(await next.bind(), false)
  assert.equal(options.cache.storage.getItem(options.cache.key), null)
})

test('withdrawal aborts pending requests and clears cache, erasure stays explicit', async () => {
  const store = cache()
  let erased = 0
  const tracker = new BeaconAttribution({
    track: (_, signal) => new Promise((_, reject) =>
      signal.addEventListener('abort', () => reject(signal.reason))),
    forget: () => erased++,
  }, { cache: store })
  tracker.setConsent(true)
  tracker.capture(url)
  const pending = tracker.track('open')
  tracker.setConsent(false)
  await assert.rejects(pending, { name: 'AbortError' })
  assert.equal(erased, 0)
  tracker.setConsent(true)
  assert.equal(await tracker.track('open'), false)
  await tracker.forget()
  assert.equal(erased, 1)
})
