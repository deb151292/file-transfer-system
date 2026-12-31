function start(connect, input, send, finish = () => {}) {
  // Callback mode returns the client immediately, including during startup.
  const client = connect({ port: 8081, local_host: '127.0.0.1' }, error => {
    if (error) client.close()
  })
  client.once('url', url => send(JSON.stringify({url}) + '\n'))
  client.once('error', () => client.close())
  client.once('close', finish)
  input.once('end', () => client.close())
  input.resume?.()
}

if (require.main === module) {
  start(require('localtunnel'), process.stdin, message => process.stdout.write(message), () => process.exit(0))
}

module.exports = { start }
