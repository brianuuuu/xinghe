// @ts-expect-error Node's built-in modules are available without @types/node.
import { test } from 'node:test'
// @ts-expect-error Node's built-in modules are available without @types/node.
import assert from 'node:assert/strict'
import { artifactDownloadUrl } from './api.ts'
import { renderMarkdown } from './sanitize.ts'

test('drops executable HTML, event attributes and dangerous link protocols', () => {
  const html = renderMarkdown([
    '<script>hidden payload</script><iframe src="https://example.com">nested</iframe>',
    '<object>object content</object><embed src="external"><svg><circle onload="bad"></circle></svg><style>css</style>',
    '<img src="x" onerror="bad" /><a onclick="evil" href="javascript:bad">visible</a>',
    '[one](jAvAsCrIpT:bad) [two](vbscript:bad) [three](data:text/html,bad)',
    '[four](java\tscript:bad) [five](javascript&#58;bad) [six](//remote.test/x)',
    '<broken onclick="bad"',
  ].join('\n'))
  assert.doesNotMatch(html, /<\/?(?:script|iframe|object|embed|svg|style|img|broken)\b/i)
  assert.doesNotMatch(html, /<[^>]*\bon\w+=|href=|hidden payload|nested|object content/)
  assert.match(html, /visible/)
  assert.match(html, /one two three/)
})

test('renders Markdown headings, paragraphs, lists, code, links and tables', () => {
  const html = renderMarkdown([
    '# 标题', '', '普通 **正文** 和 `<b>`', '', '- 条目', '- [链接](https://example.com/?x=1&y=2)',
    '', '1. 有序', '', '```html', '<img onerror="bad">', '```', '',
    '| 字段 | 值 |', '| --- | --- |', '| A | B |',
  ].join('\n'))
  assert.match(html, /<h1>标题<\/h1>/)
  assert.match(html, /<p>普通 <strong>正文<\/strong> 和 <code>&lt;b&gt;<\/code><\/p>/)
  assert.match(html, /<ul><li>条目<\/li><li><a href="https:\/\/example.com\/\?x=1&amp;y=2"/)
  assert.match(html, /<ol><li>有序<\/li><\/ol>/)
  assert.match(html, /<pre><code>&lt;img onerror=&quot;bad&quot;&gt;<\/code><\/pre>/)
  assert.match(html, /<table><thead><tr><th>字段<\/th><th>值<\/th>/)
})

test('artifact paths require exactly one reference and cannot be embedded in Markdown', () => {
  const hash = 'a'.repeat(64)
  const submission = artifactDownloadUrl(hash, { submissionId: 'SUB-1?x=2' })
  assert.equal(submission, `/api/v1/artifacts/${hash}?submission_id=SUB-1%3Fx%3D2`)
  assert.equal(artifactDownloadUrl(hash, { revisionId: 'REV-1' }), `/api/v1/artifacts/${hash}?revision_id=REV-1`)
  assert.throws(() => artifactDownloadUrl(hash, { revisionId: ' ' }))
  assert.throws(() => artifactDownloadUrl('javascript:alert', { revisionId: 'REV-1' }))
  // @ts-expect-error Verify runtime rejection of callers without a reference.
  assert.throws(() => artifactDownloadUrl(hash, {}))
  // @ts-expect-error The server accepts exactly one reference.
  assert.throws(() => artifactDownloadUrl(hash, { revisionId: 'REV-1', submissionId: 'SUB-1' }))
  assert.doesNotMatch(renderMarkdown(`[html](${submission}) <iframe src="${submission}"></iframe>`), /href=|<iframe/)
})
