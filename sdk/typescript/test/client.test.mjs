import assert from 'node:assert/strict'
import test from 'node:test'
import { BeaconClient, HttpError } from '@luminyra/beacon'

const baseUrl = 'https://gateway.test/api/'
function recording(...responses) {
  const calls = []
  const fetch = async (url, init) => {
    calls.push({ url, ...init })
    return responses.shift() ?? Response.json({})
  }
  return { options: { baseUrl, fetch, accessToken: 'current' }, calls }
}

test('Beacon redirect and public tracking never send the user token', async () => {
  const empty = () => new Response(null, { status: 204 })
  const { options, calls } = recording(empty(), Response.json({ code: 'new' }), empty(), empty())
  const client = new BeaconClient(options)
  assert.equal(client.redirectUrl('test'), baseUrl + 'r/test')
  assert.equal(await client.track({ touch: 'touch', event: 'open' }), undefined)
  assert.equal(calls[0].headers.has('Authorization'), false)
  assert.equal((await client.share('test')).code, 'new')
  await client.bind('touch')
  await client.forget()
  assert.deepEqual(calls.map(call => call.url), ['events', 'share', 'bind', 'forget'].map(s => baseUrl + 'beacon/v1/' + s))
  for (const call of calls.slice(1)) assert.equal(call.headers.get('Authorization'), 'Bearer current')
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new BeaconClient({ ...options, accessToken }).forget(), TypeError)
  }
  await assert.rejects(new BeaconClient({ ...options, accessToken: 'user' }).forget(),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})
