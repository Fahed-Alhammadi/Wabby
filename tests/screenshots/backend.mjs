// A tiny app to stand behind the demo reverse proxies.
import http from 'node:http'
http.createServer((req, res) => {
  if (req.url.startsWith('/slow')) return setTimeout(() => res.end('slow'), 400 + Math.random() * 600)
  if (req.url.startsWith('/boom')) return (res.writeHead(500), res.end('boom'))
  if (req.url.startsWith('/missing')) return (res.writeHead(404), res.end('nope'))
  setTimeout(() => {
    res.writeHead(200, { 'Content-Type': 'text/html' })
    res.end('<h1>demo app</h1>' + 'x'.repeat(Math.floor(Math.random() * 20000)))
  }, Math.random() * 60)
}).listen(19001, '127.0.0.1')

