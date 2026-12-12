// JSON evidence display (lib/evidence-json.ts). Two real captures drive it:
// - a Gremlin job result (`{"requestId":…,"result":{"data":["uid=0(root) …"]}}`);
// - a MinIO object read whose `body` field is itself a JSON document (Terraform
//   state with the MinIO root password inside escaped quotes).
// The transform is display-only: indentation is restored, nested documents are
// offered separately, and anything that is not JSON returns null.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parseJSONEvidence } from '../src/lib/evidence-json.ts'

test('a JSON document is re-indented and kept verbatim in value', () => {
  const raw = '{"requestId":"147cf5","status":{"code":200},"result":{"data":["flag{46142d39}"]}}'
  const parsed = parseJSONEvidence(raw)
  assert.ok(parsed)
  assert.ok(parsed!.text.includes('\n  "requestId": "147cf5"'), 'indentation is restored')
  assert.deepEqual(parsed!.nested, [])
  assert.deepEqual(JSON.parse(parsed!.text), JSON.parse(raw), 'the value is unchanged')
})

test('a string field holding a JSON document is offered as its own block', () => {
  const inner = JSON.stringify({ version: 4, resources: [{ name: 'minio_root_bootstrap' }] })
  const raw = JSON.stringify({ body: inner, key: 'terraform/prod.tfstate', bucket: 'infra-artifacts' })
  const parsed = parseJSONEvidence(raw)
  assert.ok(parsed)
  assert.equal(parsed!.nested.length, 1)
  assert.equal(parsed!.nested[0]!.key, 'body')
  assert.ok(parsed!.nested[0]!.text.includes('"version": 4'), 'the nested document is readable')
  assert.ok(parsed!.nested[0]!.text.includes('\n  '), 'the nested document is indented too')
})

test('the submit result line after a JSON body is kept, not parsed away', () => {
  const raw = '{"correct":true,"awarded":100,"cumulative_score":100}\nHTTP:200\n'
  const parsed = parseJSONEvidence(raw)
  assert.ok(parsed)
  assert.ok(parsed!.text.endsWith('\n\nHTTP:200'), 'the recorded status stays visible')
  assert.deepEqual(parsed!.nested, [])
})

test('non-JSON evidence returns null so the caller keeps the plain text view', () => {
  assert.equal(parseJSONEvidence('plain note'), null)
  assert.equal(parseJSONEvidence('{"broken": '), null)
  assert.equal(parseJSONEvidence('"just a string"'), null)
  assert.equal(parseJSONEvidence(''), null)
})
