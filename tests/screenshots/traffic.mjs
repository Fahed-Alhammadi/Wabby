// Sample traffic for the screenshots, as if a proxy in front passed the visitor's address on.
// It uses node:http because fetch cannot set the Host header: with fetch every request lands on
// an unknown host and nothing is counted or blocked.
import http from 'node:http'
const nets = [20, 20, 20, 20, 46, 46, 46, 81, 81, 86, 86, 86, 90, 103, 103, 61, 177, 203, 139, 151, 188, 24, 83, 185, 31, 58, 77, 77, 200, 121, 41, 156, 176, 94]
const hosts = [...Array(6).fill('shop.localhost'), ...Array(5).fill('blog.localhost'), ...Array(5).fill('notes.localhost'), ...Array(3).fill('wiki.localhost'), 'docs.localhost']
const paths = [...Array(14).fill('/'), '/about', '/pricing', '/slow', '/slow', '/missing', ...Array(6).fill('/api/items'), '/favicon.ico', '/robots.txt', ...(Math.random() < 0.5 ? ['/boom'] : [])]
const bad = ["/?id=1'%20OR%20'1'='1", '/?q=%3Cscript%3Ealert(1)%3C/script%3E', '/.env', '/wp-login.php', '/..%2f..%2fetc/passwd', '/?cmd=;cat%20/etc/passwd']
const uas = ['Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15', 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0 Safari/537.36', 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile/15E148', 'curl/8.7.1', 'sqlmap/1.8', 'Nikto/2.5']
const pick = (a) => a[Math.floor(Math.random() * a.length)]
const n = Number(process.argv[2] ?? 600)
let done = 0
const codes = {}
const one = () => new Promise((res) => {
  const ip = `${pick(nets)}.${1 + Math.floor(Math.random() * 6)}.${Math.floor(Math.random() * 4)}.${1 + Math.floor(Math.random() * 20)}`
  const attack = Math.random() < 0.09
  const headers = { Host: pick(hosts), 'X-Forwarded-For': ip, 'User-Agent': attack && Math.random() < 0.3 ? pick(uas.slice(4)) : pick(uas.slice(0, 4)), Accept: 'text/html' }
  if (Math.random() < 0.3) headers.Referer = 'https://www.google.com/'
  const r = http.request({ host: '127.0.0.1', port: Number(process.env.SHOT_HTTP_PORT), path: attack ? pick(bad) : pick(paths), headers }, (resp) => { codes[resp.statusCode] = (codes[resp.statusCode] ?? 0) + 1; resp.resume(); resp.on('end', res) })
  r.on('error', res); r.end(); done++
})
await Promise.all(Array.from({ length: 6 }, async () => { while (done < n) await one() }))
console.log('requests sent', done, JSON.stringify(codes))
