// Only the renderer emits markup. Source HTML is discarded, and all emitted text
// (including code, headings, link labels and attributes) is escaped at the sink.
const escape = (value: string) => value.replace(/[&<>"']/g, char => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
})[char]!)

function stripHtml(source: string) {
  const tag = /<!--(?:[\s\S]*?-->|[\s\S]*$)|<\/?([a-z][\w:-]*)(?=[\s/>])(?:[^<>"']|"[^"]*"|'[^']*')*>|<![^>]*>/gi
  const blocked = new Set(['script', 'iframe', 'object', 'embed', 'svg', 'style', 'math', 'template'])
  const stack: string[] = []
  let text = ''
  let offset = 0
  for (const match of source.matchAll(tag)) {
    if (!stack.length) text += source.slice(offset, match.index)
    offset = match.index + match[0].length
    const name = match[1]?.toLowerCase()
    if (!name || !blocked.has(name) || name === 'embed') continue
    if (match[0].startsWith('</')) {
      if (stack.at(-1) === name) stack.pop()
    } else if (!(name === 'svg' || name === 'math') || !match[0].endsWith('/>')) {
      stack.push(name)
    }
  }
  return stack.length ? text : text + source.slice(offset)
}

function safeUrl(raw: string): string | null {
  const value = raw.trim()
  // Avoid entity/control obfuscation, protocol-relative URLs and URL path rewrites.
  if (!value || /[\s\x00-\x1f\x7f\\]|&(?:#|[a-z]+;)/i.test(value) || value.startsWith('//')) return null
  try {
    const url = new URL(value, 'https://preview.invalid/')
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
    if (url.username || url.password || /^\/api(?:\/|$)/i.test(decodeURIComponent(url.pathname))) return null
    return value
  } catch {
    return null
  }
}

function inline(source: string) {
  const tokens = /(`[^`\n]+`)|(!?\[([^\]\n]+)\]\(([^\n)]*)\))|(\*\*([^*\n]+)\*\*)/g
  let result = ''
  let offset = 0
  for (const match of source.matchAll(tokens)) {
    result += escape(source.slice(offset, match.index))
    offset = match.index + match[0].length
    if (match[1]) result += `<code>${escape(match[1].slice(1, -1))}</code>`
    else if (match[2]) {
      const href = safeUrl(match[4])
      const label = escape(match[3])
      result += href && !match[2].startsWith('!') ? `<a href="${escape(href)}" rel="noreferrer">${label}</a>` : label
    } else result += `<strong>${escape(match[6])}</strong>`
  }
  return result + escape(source.slice(offset))
}
const listItem = /^\s*(?:([-+*])|\d+[.)])\s+(.+)$/
const heading = /^(#{1,6})\s+(.+)$/
const cells = (row: string) => row.trim().replace(/^\||\|$/g, '').split('|').map(cell => cell.trim())

export function renderMarkdown(source: string): string {
  // Preserve verbatim fenced/inline code while dropping embedded HTML elsewhere.
  const chunks = source.replace(/\r\n?/g, '\n').split(/(^[ \t]*```[^\n]*\n[\s\S]*?(?:^[ \t]*```[ \t]*$|(?![\s\S])))/m)
  const rendered: string[] = []
  // Drop dangerous raw HTML blocks across Markdown boundaries before restoring protected code.
  const protectedCode: string[] = []
  const marker = '\u0000'
  const protect = (code: string) => { protectedCode.push(code); return `${marker}${protectedCode.length - 1}${marker}` }
  const safeSource = stripHtml(chunks.map((chunk, index) => {
    const clean = chunk.replaceAll(marker, '')
    return index % 2 ? protect(clean) : clean.replace(/`[^`\n]+`/g, protect)
  }).join(''))
  const restore = (value: string) => value.replace(/\u0000(\d+)\u0000/g, (_, id: string) => protectedCode[Number(id)])
  const renderInline = (value: string) => inline(restore(value))
  const rows = safeSource.split('\n')
  for (let i = 0; i < rows.length;) {
    const row = rows[i]
    if (!row.trim()) { i++; continue }
    const fenced = restore(row)
    if (fenced.includes('\n') && /^[ \t]*```/.test(fenced)) {
      const code = fenced.slice(fenced.indexOf('\n') + 1).replace(/\n?[ \t]*```[ \t]*$/, '')
      rendered.push(`<pre><code>${escape(code)}</code></pre>`)
      i++
      continue
    }
    const head = row.match(heading)
    if (head) {
      const level = head[1].length
      rendered.push(`<h${level}>${renderInline(head[2])}</h${level}>`)
      i++
      continue
    }
    const item = row.match(listItem)
    if (item) {
      const tag = item[1] ? 'ul' : 'ol'
      const entries: string[] = []
      for (let next: RegExpMatchArray | null = item; next && Boolean(next[1]) === Boolean(item[1]); next = rows[++i]?.match(listItem) ?? null) {
        entries.push(`<li>${renderInline(next[2])}</li>`)
      }
      rendered.push(`<${tag}>${entries.join('')}</${tag}>`)
      continue
    }
    const divider = rows[i + 1]
    if (row.includes('|') && divider && cells(divider).every(cell => /^:?-{3,}:?$/.test(cell))) {
      const headers = cells(row)
      const header = headers.map(cell => `<th>${renderInline(cell)}</th>`).join('')
      const body: string[] = []
      for (i += 2; rows[i]?.includes('|'); i++) {
        const values = cells(rows[i])
        body.push(`<tr>${headers.map((_, col) => `<td>${renderInline(values[col] ?? '')}</td>`).join('')}</tr>`)
      }
      rendered.push(`<table><thead><tr>${header}</tr></thead><tbody>${body.join('')}</tbody></table>`)
      continue
    }
    const paragraph = [row]
    while (rows[++i]?.trim() && !heading.test(rows[i]) && !listItem.test(rows[i]) && !rows[i].startsWith(marker)
      && !(rows[i].includes('|') && rows[i + 1]?.includes('|') && cells(rows[i + 1]).every(cell => /^:?-{3,}:?$/.test(cell)))) {
      paragraph.push(rows[i])
    }
    rendered.push(`<p>${renderInline(paragraph.join('\n'))}</p>`)
  }
  return rendered.join('\n')
}
