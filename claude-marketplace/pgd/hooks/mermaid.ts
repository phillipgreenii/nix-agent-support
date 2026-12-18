import { FENCE_CLOSED } from './links'

// A hooks module may import only its own files by relative path and "claude-code": the engine
// refuses the whole module otherwise (a `node:os` import here once removed the band and every
// link rule from every session). So the link is built with pure string work: no Buffer, no btoa.
const EDITOR_URL = 'https://mermaid.phillipg.localhost/edit'

// A link longer than this is not appended: terminals and markdown renderers handle very long
// URLs badly (a hyperlink escape is cut or wraps), and a diagram that big is better read in the
// fence above the link.
const MAX_URL_LENGTH = 8192

// Mermaid fences in the transcript: a render pass claims CLOSED mermaid fences only, keeps the
// source visible and appends a link that opens the diagram in the operator's local Mermaid Live
// Editor (nothing leaves the machine). An open fence (still streaming) is left byte-for-byte, so
// a half-written diagram is never claimed. The fence definition is the one the protected-span
// pass in links.ts uses (FENCE_CLOSED), so the two cannot disagree.
const MERMAID_INFO = /^ {0,3}(`{3,}|~{3,})[ \t]*mermaid(?:[ \t{][^\n]*)?\n/i
const CLOSING_RUN = /(`{3,}|~{3,})[`~]*[ \t]*$/

const B64URL = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'

// UTF-8 bytes of a string without TextEncoder (the engine's globals are not guaranteed).
function utf8Bytes(s: string): number[] {
  const out: number[] = []
  for (const ch of s) {
    const c = ch.codePointAt(0) as number
    if (c < 0x80) out.push(c)
    else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f))
    else if (c < 0x10000) out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f))
    else out.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 0x3f), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f))
  }
  return out
}

// URL-safe base64 without padding, the form the Live Editor's `#base64:` state reads (js-base64
// decodes both the URL-safe and the standard alphabet).
export function base64Url(s: string): string {
  const b = utf8Bytes(s)
  let out = ''
  for (let i = 0; i < b.length; i += 3) {
    const n = (b[i] << 16) | ((b[i + 1] ?? 0) << 8) | (b[i + 2] ?? 0)
    out += B64URL[(n >> 18) & 63] + B64URL[(n >> 12) & 63]
    if (i + 1 < b.length) out += B64URL[(n >> 6) & 63]
    if (i + 2 < b.length) out += B64URL[n & 63]
  }
  return out
}

// The diagram text between the opening and closing fence lines.
export function fenceSource(fence: string): string {
  const head = MERMAID_INFO.exec(fence)
  if (!head) return ''
  const rest = fence.slice(head[0].length)
  const close = CLOSING_RUN.exec(rest)
  const body = close ? rest.slice(0, close.index) : rest
  return body.replace(/\n$/, '')
}

// The Live Editor URL for one fence, or '' when it would exceed MAX_URL_LENGTH.
export function mermaidEditorUrl(source: string): string {
  const state = JSON.stringify({ code: source, mermaid: JSON.stringify({ theme: 'default' }) })
  const url = `${EDITOR_URL}#base64:${base64Url(state)}`
  return url.length > MAX_URL_LENGTH ? '' : url
}

export function appendMermaidLinks(text: string, urlFor: (source: string) => string = mermaidEditorUrl): string {
  if (typeof text !== 'string' || !/mermaid/i.test(text)) return text
  return text.replace(FENCE_CLOSED, m => {
    const head = MERMAID_INFO.exec(m)
    if (!head) return m
    // the shared fence regex may back off an opening run (a four-backtick opener closed by three);
    // claim only when the closing run is at least as long as the opening one
    const close = CLOSING_RUN.exec(m.slice(head[0].length - 1))
    if (!close || close[0].trimEnd().length < head[1].length) return m
    const url = urlFor(fenceSource(m))
    return url ? `${m}\n\n[mermaid diagram (open in local editor)](${url})` : m
  })
}
