const test = require('node:test')
const assert = require('node:assert/strict')
const { EventEmitter, once } = require('node:events')
const HostTransformer = require('localtunnel/lib/HeaderHostTransformer')

test('forwarding rewrites the host and preserves the browser origin', async () => {
  const stream = new HostTransformer({host: '127.0.0.1'})
  const output = once(stream, 'data')
  stream.end('POST /pair HTTP/1.1\r\nHost: fixture.invalid\r\nOrigin: https://fixture.invalid\r\n\r\n')
  assert.equal(String((await output)[0]), 'POST /pair HTTP/1.1\r\nHost: 127.0.0.1\r\nOrigin: https://fixture.invalid\r\n\r\n')
})

test('a reused connection preserves the second request host', async () => {
  const stream = new HostTransformer({host: '127.0.0.1'})
  const request = 'GET /status HTTP/1.1\r\nHost: fixture.loca.lt\r\n\r\n'
  const first = once(stream, 'data')
  stream.write(request)
  assert.match(String((await first)[0]), /Host: 127\.0\.0\.1/)
  const second = once(stream, 'data')
  stream.end(request)
  assert.equal(String((await second)[0]), request)
})

test('only the guest port is forwarded and shutdown closes the client', () => {
  const { start } = require('./helper')
  const client = new EventEmitter()
  const input = new EventEmitter()
  let closed = false
  client.close = () => { closed = true; client.emit('close') }
  const messages = []
  start(options => {
    assert.deepEqual(options, { port: 8081, local_host: '127.0.0.1' })
    return client
  }, input, message => messages.push(JSON.parse(message)))
  assert.equal(messages.length, 0)
  client.emit('url', 'https://fixture.invalid')
  assert.deepEqual(messages, [{url: 'https://fixture.invalid'}])
  input.emit('end')
  assert.equal(closed, true)
})

test('a client error closes the helper without publishing a URL', () => {
  const { start } = require('./helper')
  const client = new EventEmitter()
  let finished = false
  client.close = () => client.emit('close')
  start(() => client, new EventEmitter(), () => assert.fail('unexpected URL'), () => { finished = true })
  client.emit('error', new Error('fixture'))
  assert.equal(finished, true)
})
