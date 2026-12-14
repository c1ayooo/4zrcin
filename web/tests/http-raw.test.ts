// Evidence HTTP parsing (lib/http-raw.ts). Evidence is untrusted opaque text:
// the parser must recognize the shapes executors actually write and refuse
// everything else so callers fall back to the plain <pre> view.
//
// The three shapes come from real files in a CTF case:
// - the one-line digest from the screenshot (`GET /x -> HTTP/1.1 404 ... | CT:...`);
// - full RFC-style request/response packets;
// - a `## GET /path <remark>` note line above the captured response, followed by
//   a `## <说明>` section with a second observation of the same request. The
//   request line and the second section used to be swallowed into the body.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parseHTTPExchanges, type HTTPRecord } from '../src/lib/http-raw.ts'

function firstExchange(records: HTTPRecord[] | null) {
  const first = records?.[0]
  assert.ok(first && first.kind === 'exchange', 'the first record is an exchange')
  return first.exchange
}

test('the executor one-line digest becomes a response with normalized headers', () => {
  const text = [
    '# 2026-12-11 GET-only 0.5s interval',
    'GET /api/actuator -> HTTP/1.1 404 Not Found | Server: nginx/1.14.1 | CT:application/json;charset=UTF-8 | CL: 133 | Len:133 | XPad',
    '  body[133]: {"timestamp":"2026-12-11"}',
    '  "error":"Not Found"\\n\\n',
  ].join('\n')
  const parsed = parseHTTPExchanges(text)
  assert.ok(parsed, 'a digest should parse')
  assert.equal(parsed!.length, 1)
  const ex = firstExchange(parsed)
  assert.equal(ex.mode, 'summary')
  assert.equal(ex.note, '2026-12-11 GET-only 0.5s interval')
  assert.match(ex.request.start, /^GET \/api\/actuator/)
  assert.ok(ex.request.start.includes('摘要未记录请求协议'), 'no invented request protocol')
  assert.equal(ex.response!.start, 'HTTP/1.1 404 Not Found')
  const headers = Object.fromEntries(ex.response!.headers)
  assert.equal(headers['Server'], 'nginx/1.14.1')
  assert.equal(headers['Content-Type'], 'application/json;charset=UTF-8', 'CT maps to Content-Type')
  assert.equal(headers['Content-Length'], '133', 'CL maps to Content-Length')
  assert.ok('观察到的字节数（Len）' in headers, 'Len is shown as a measurement, not a wire header')
  assert.ok(headers['XPad'] === '', 'unknown bare tokens are kept verbatim')
  assert.ok(ex.response!.body.includes('"error":"Not Found"'), 'body is carried through')
  assert.ok(ex.response!.body.includes('\n'), 'literal \\n is restored for display')
})

test('a full raw request + response splits into two messages at the status line', () => {
  const text = [
    'POST /login HTTP/1.1',
    'Host: target.local',
    'Content-Type: application/x-www-form-urlencoded',
    '',
    'user=admin',
    'HTTP/1.1 302 Found',
    'Location: /dashboard',
    'Set-Cookie: sid=abc',
    '',
    'redirecting',
  ].join('\r\n')
  const parsed = parseHTTPExchanges(text)
  assert.ok(parsed)
  assert.equal(parsed!.length, 1)
  const ex = firstExchange(parsed)
  assert.equal(ex.mode, 'raw')
  assert.equal(ex.request.start, 'POST /login HTTP/1.1')
  assert.equal(ex.request.body, 'user=admin')
  assert.equal(ex.response!.start, 'HTTP/1.1 302 Found')
  assert.equal(ex.response!.headers.length, 2)
  assert.equal(ex.response!.body, 'redirecting')
})

test('a body containing HTTP/1.1 text is not mistaken for a second message', () => {
  const text = [
    'GET / HTTP/1.1',
    'Host: x',
    '',
    'body says HTTP/1.1 200 OK inline but not at a message boundary',
  ].join('\n')
  const parsed = parseHTTPExchanges(text)
  assert.equal(parsed!.length, 1)
  assert.equal(firstExchange(parsed).request.body.includes('HTTP/1.1 200 OK'), true)
  assert.equal(firstExchange(parsed).response, undefined)
})

// Real file: proxy.php SSRF capture (`.evidence/objects/220c2b59…`, 955 bytes).
// Its request has no wire bytes — the operator wrote `## GET <url>  <说明>` and
// pasted the response — and the second `##` line labels a different response
// body observed through the same request.
test('a `## METHOD path` note line becomes the request, and later `##` sections stay visible', () => {
  const text = [
    '# 采集时间 2026-12-12T06:02+08:00 外部直接访问 web-portal proxy.php（未登录）',
    '## GET /proxy.php?url=http://172.18.0.3:8080/login  （从宿主机→10.0.181.144，未带任何会话）',
    'HTTP/1.1 200 OK',
    'Server: nginx/1.18.0',
    'Content-Type: text/html; charset=utf-8',
    '',
    '<!DOCTYPE html>',
    '<title>核心业务管理系统 - 登录</title>',
    '## 同一请求命中内部 OA 登录页',
    '<title>深科OA办公系统 - 登录</title>',
  ].join('\n')
  const parsed = parseHTTPExchanges(text)
  assert.ok(parsed)
  assert.equal(parsed!.length, 2, 'one exchange plus one remark section')

  const ex = firstExchange(parsed)
  assert.equal(ex.mode, 'note')
  assert.equal(ex.note, '采集时间 2026-12-12T06:02+08:00 外部直接访问 web-portal proxy.php（未登录）')
  assert.equal(ex.requestNote, '（从宿主机→10.0.181.144，未带任何会话）')
  assert.ok(ex.request.start.startsWith('GET /proxy.php?url=http://172.18.0.3:8080/login'))
  assert.ok(ex.request.start.includes('备注行未记录请求协议'), 'no invented request protocol')
  assert.equal(ex.response!.start, 'HTTP/1.1 200 OK')
  assert.ok(ex.response!.body.includes('核心业务管理系统'), 'the response body stays with its own section')
  assert.ok(!ex.response!.body.includes('深科OA'), 'the next section is not swallowed into this body')

  const remark = parsed![1]!
  assert.equal(remark.kind, 'remark')
  assert.ok(remark.kind === 'remark' && remark.heading === '同一请求命中内部 OA 登录页')
  assert.ok(remark.kind === 'remark' && remark.text.includes('深科OA办公系统'))
})

test('a note line may carry the request headers and body without a status line', () => {
  const text = [
    '## POST /api/login',
    'Host: target.local',
    'Content-Type: application/json',
    '',
    '{"user":"admin"}',
  ].join('\n')
  const ex = firstExchange(parseHTTPExchanges(text))
  assert.equal(ex.mode, 'note')
  assert.equal(ex.request.headers.length, 2)
  assert.equal(ex.request.body, '{"user":"admin"}')
  assert.equal(ex.response, undefined)
})

test('non-HTTP evidence returns null so the caller keeps the plain text view', () => {
  assert.equal(parseHTTPExchanges('just a plain note'), null)
  assert.equal(parseHTTPExchanges(''), null)
  assert.equal(parseHTTPExchanges('GET /missing-protocol'), null)
  assert.equal(parseHTTPExchanges('## 只有说明\n没有报文'), null, 'remarks alone are not an HTTP record')
})
