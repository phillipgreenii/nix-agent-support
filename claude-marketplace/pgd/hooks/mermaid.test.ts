// Tests of the mermaid fence claimer: closed fences get a local-editor link, everything else is untouched.
import { expect, test } from 'claude-code/testing'
import { appendMermaidLinks, base64Url, fenceSource, mermaidEditorUrl } from './mermaid'

const url = (s: string): string => `https://example.invalid/${s.length}`
const link = (s: string): string => `\n\n[mermaid diagram (open in local editor)](${url(fenceSource(s))})`

// the inverse of base64Url, for the round trip
function decode(b64: string): string {
  const alpha = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
  let bits = ''
  for (const c of b64) bits += alpha.indexOf(c).toString(2).padStart(6, '0')
  const bytes: number[] = []
  for (let i = 0; i + 8 <= bits.length; i += 8) bytes.push(parseInt(bits.slice(i, i + 8), 2))
  return decodeURIComponent(bytes.map(b => '%' + b.toString(16).padStart(2, '0')).join(''))
}

test('a closed backtick mermaid fence keeps its source and gets a link appended', () => {
  const fence = '```mermaid\ngraph TD\n  A --> B\n```'
  expect(appendMermaidLinks(`before\n${fence}\nafter`, url)).toBe(`before\n${fence}${link(fence)}\nafter`)
  expect(appendMermaidLinks(fence, url)).toBe(fence + link(fence))
})

test('a closed tilde mermaid fence is claimed too', () => {
  const fence = '~~~mermaid\ngraph TD\n~~~'
  expect(appendMermaidLinks(fence, url)).toBe(fence + link(fence))
})

test('an open (unterminated) fence is left byte-for-byte', () => {
  for (const t of ['```mermaid\ngraph TD\n  A --> B', '```mermaid\n', '```mer', '~~~mermaid\ngraph TD\n', 'x\n```mermaid\ngraph']) {
    expect(appendMermaidLinks(t, url)).toBe(t)
  }
})

test('a four-space indented fence is indented code and is left byte-for-byte', () => {
  const t = 'text\n\n    ```mermaid\n    graph TD\n    ```\n'
  expect(appendMermaidLinks(t, url)).toBe(t)
})

test('other languages and a shorter closing run are not claimed', () => {
  const js = '```js\nmermaid\n```'
  expect(appendMermaidLinks(js, url)).toBe(js)
  const shortClose = '````mermaid\ngraph\n```'
  expect(appendMermaidLinks(shortClose, url)).toBe(shortClose)
})

test('two closed fences each get their own link', () => {
  const a = '```mermaid\na\n```'
  const b = '```mermaid\nbb\n```'
  expect(appendMermaidLinks(`${a}\n${b}`, url)).toBe(`${a}${link(a)}\n${b}${link(b)}`)
})

test('fenceSource returns the text between the fence lines', () => {
  expect(fenceSource('```mermaid\ngraph TD\n  A --> B\n```')).toBe('graph TD\n  A --> B')
  expect(fenceSource('~~~mermaid\nx\n~~~')).toBe('x')
})

test('base64Url matches known vectors and is URL safe without padding', () => {
  expect(base64Url('')).toBe('')
  expect(base64Url('f')).toBe('Zg')
  expect(base64Url('fo')).toBe('Zm8')
  expect(base64Url('foo')).toBe('Zm9v')
  expect(/[+/=]/.test(base64Url('ûÿ?'))).toBe(false)
})

test('the default link goes to the local editor and its state decodes to the fence source', () => {
  const source = 'graph TD\n  A["café → \u{1F600}"] --> B'
  const fence = '```mermaid\n' + source + '\n```'
  const out = appendMermaidLinks(fence)
  const m = /\(https:\/\/mermaid\.phillipg\.localhost\/edit#base64:([A-Za-z0-9_-]+)\)/.exec(out)
  expect(m === null).toBe(false)
  const state = JSON.parse(decode((m as RegExpExecArray)[1]))
  expect(state.code).toBe(source)
  expect(JSON.parse(state.mermaid)).toEqual({ theme: 'default' })
  expect(out.includes('file://')).toBe(false)
})

test('an oversized fence gets no link and is left byte-for-byte', () => {
  const fence = '```mermaid\ngraph TD\n' + '  A --> B\n'.repeat(1500) + '```'
  expect(mermaidEditorUrl(fenceSource(fence))).toBe('')
  expect(appendMermaidLinks(fence)).toBe(fence)
})
