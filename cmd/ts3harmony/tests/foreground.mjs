// Node.js >= 22.13. Run with: node cmd/ts3harmony/tests/foreground.mjs
// Exercise the page's actual asynchronous handlers without an emulator. These
// mocks cover ordering and permission decisions, not ArkUI rendering or OHAudio.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { stripTypeScriptTypes } from 'node:module'
import { runInNewContext } from 'node:vm'
import { setImmediate as tick } from 'node:timers/promises'

const source = readFileSync(new URL('../entry/src/main/ets/pages/Index.ets', import.meta.url), 'utf8')
const start = source.indexOf('interface VoiceRequest')
const end = source.indexOf('@Builder')
assert.ok(start >= 0 && end > start, 'Expected page handlers before ArkUI builders')
// Remove only the ArkUI-specific declaration and decorators.
const handlers = source.slice(start, end)
  .replace(/@Entry\s+@Component\s+struct Index/, 'class Index')
  .replaceAll('@State ', '') + '}\nIndex'

const calls = []
const requests = []
const timers = new Map()
let timerId = 0
let stops = 0
function pending(queue, request) {
  return new Promise((resolve, reject) => queue.push({ request, resolve, reject }))
}
const Index = runInNewContext(stripTypeScriptTypes(handlers), {
  wespeak: {
    call: raw => pending(calls, JSON.parse(raw)),
    stop: () => { stops++ }
  },
  abilityAccessCtrl: {
    createAtManager: () => ({ requestPermissionsFromUser: (_, list) => pending(requests, Array.from(list)) }),
    GrantStatus: { PERMISSION_GRANTED: 0 }
  },
  setTimeout: fn => { timers.set(++timerId, fn); return timerId },
  clearTimeout: id => timers.delete(id)
})
const page = new Index()
page.getUIContext = () => ({ getHostContext: () => ({ filesDir: '/private/files' }) })
const snapshot = {
  ok: true, connected: true, sessionId: 'first', channelId: '1', channels: [], members: [],
  microphone: false, inputMuted: true, output: true, error: ''
}
async function reply(update = {}) {
  assert.equal(calls.length, 1)
  calls.shift().resolve(JSON.stringify({ ...snapshot, ...update }))
  await tick()
}
function poll() {
  assert.equal(timers.size, 1)
  const [id, run] = timers.entries().next().value
  timers.delete(id)
  run()
  assert.equal(timers.size, 0, 'another poll scheduled before the current one finished')
  assert.deepEqual(calls[0].request, { op: 'state', sessionId: 'first' })
  return calls.shift()
}

page.address = ' voice.example.org '
page.nickname = ' Player '
page.password = ' secret '
const opening = page.connect()
assert.equal(requests.length, 0)
assert.deepEqual(calls[0].request, {
  op: 'connect', configDir: '/private/files', address: 'voice.example.org',
  nickname: 'Player', password: ' secret ', microphone: false
})
assert.equal(page.password, '')
await reply()
await opening
const initial = page.state
poll().resolve(JSON.stringify(snapshot))
await tick()
assert.equal(page.state, initial, 'identical poll invalidated the view')

// Channel IDs must survive a JS round trip, even above Number.MAX_SAFE_INTEGER.
const late = poll()
const id = '18446744073709551615'
page.choose({ id, name: 'Private', locked: true })
assert.equal(page.targetId, id)
assert.equal(calls.length, 0)
page.act({ op: 'join', channelId: id, password: 'wrong' })
assert.equal(calls[0].request.sessionId, 'first')
await reply({ ok: false, error: 'invalid' })
assert.equal(page.error, 'invalid')
assert.equal(page.targetId, id)
page.act({ op: 'join', channelId: id, password: 'correct' })
await reply({ channelId: id })
late.resolve(JSON.stringify(snapshot))
await tick()
assert.equal(page.state.channelId, id, 'stale poll changed the selected channel')
assert.equal(page.targetId, '')
assert.equal(page.error, '')
page.onPageHide()
assert.equal(stops, 1)
assert.equal(timers.size, 0)

// A late permission result must never initiate a connection in the background.
page.requestMic = true
const canceled = page.connect()
page.onPageHide()
requests.shift().resolve({ authResults: [0] })
await canceled
assert.equal(calls.length, 0)

for (const granted of [false, true]) {
  page.requestMic = true
  const connecting = page.connect()
  await page.connect()
  assert.equal(requests.length, 1)
  assert.deepEqual(requests[0].request, ['ohos.permission.MICROPHONE'])
  assert.equal(calls.length, 0)
  requests.shift().resolve({ authResults: [granted ? 0 : -1] })
  await tick()
  assert.equal(calls[0].request.microphone, granted)
  await reply({ microphone: granted, inputMuted: !granted })
  await connecting
  if (granted) {
    page.act({ op: 'mute', muted: true })
    assert.deepEqual(calls[0].request, { op: 'mute', sessionId: 'first', muted: true })
    await reply({ microphone: true })
    assert.equal(page.state.inputMuted, true)
  }
  const old = poll()
  page.leave()
  old.resolve(JSON.stringify(snapshot))
  await tick()
  assert.equal(page.state.connected, false)
  assert.equal(timers.size, 0)
}

const failed = page.connect()
calls.shift().reject(new Error('private details'))
await failed
assert.ok(page.error && !page.error.includes('private details'))
assert.equal(page.busy, false)
assert.equal(timers.size, 0)
console.log('PASS HarmonyOS foreground session, permission, channel and cancellation checks')
