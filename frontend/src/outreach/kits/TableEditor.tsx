import { useEffect, useRef } from 'react'
import { KitionEmbed, EmbedConflictError, type EmbedEditor, type EmbedTheme, type StorageProvider } from '@kition/embed'
import { confirm, invoke, kitPackages, listen } from '../app/native'
import { DocumentService, FileService } from '../../../bindings/github.com/sitemoment/sitemoment-desktop/internal/outreach/services'
import { currentScheme, useScheme } from '../app/prefs'
import { t, locale } from '../app/i18n'

// The kit editors (kit.table for .ktable, kit.note for .md) mounted with @kition/embed, the
// public npm package (pinned in package.json); the kit packages themselves come from the Go host's
// kit origin. The page is the editor's host: the workspace is its storage, and host
// writes to an open document arrive as document-request events and run in the editor.

const editors = new Map<string, EmbedEditor>()
const releases = new Map<string, Promise<unknown>>()
// Host requests and saves share one queue per editor, so they never interleave.
const operations = new WeakMap<EmbedEditor, Promise<unknown>>()
function ordered<T>(editor: EmbedEditor, work: () => Promise<T>): Promise<T> { const next = (operations.get(editor) || Promise.resolve()).catch(() => {}).then(work); operations.set(editor, next); return next }
export async function saveEditors() { for (const editor of editors.values()) await ordered(editor, () => editor.save()) }

// The editor follows the app's resolved scheme; the host supplies its colors as tokens, so they
// mirror styles/theme.css.
const kitTokens = {
  light: { '--kit-surface': '#ffffff', '--kit-surface-muted': '#f7f7f8', '--kit-canvas': '#f2f2f4', '--kit-text': '#1c1d21', '--kit-text-muted': '#5c5f6a', '--kit-border': '#e1e1e6', '--kit-primary': '#5b5bd6', '--kit-primary-text': '#ffffff', '--kit-primary-soft': 'rgba(91, 91, 214, 0.12)', '--kit-danger': '#b42323', '--kit-shadow-card': '0 1px 2px rgba(16,17,26,.04), 0 2px 8px rgba(16,17,26,.04)' },
  dark: { '--kit-surface': '#0f1011', '--kit-surface-muted': '#151618', '--kit-canvas': '#0b0b0c', '--kit-text': '#e8e8ea', '--kit-text-muted': '#9b9ca3', '--kit-border': '#2a2b2f', '--kit-primary': '#7c7ff5', '--kit-primary-text': '#ffffff', '--kit-primary-soft': 'rgba(124, 127, 245, 0.18)', '--kit-danger': '#f27a7a', '--kit-shadow-card': '0 0 0 1px rgba(255,255,255,.05), 0 8px 24px rgba(0,0,0,.4)' },
}
const kitTheme = (scheme: 'light' | 'dark'): EmbedTheme => ({ colorScheme: scheme, tokens: kitTokens[scheme], brand: 'host' })

const toBase64 = (bytes: Uint8Array) => { let s = ''; for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000)); return btoa(s) }
const fromBase64 = (text: string) => Uint8Array.from(atob(text), (c) => c.charCodeAt(0))
const isConflict = (error: unknown) => /changed elsewhere/i.test(String(error))

type DocumentRequest = { id: string; session: string; path: string; steps: { command: string; params?: Record<string, unknown> }[]; origin: 'agent' | 'system'; originLabel?: string }
type Props = { root: string; path?: string; generate?: boolean; onConnection?: (editor: EmbedEditor | null) => void; onState?: (state: { dirty: boolean }) => void; onError: (message: string) => void; onOpen?: (path: string) => Promise<unknown> }

export function TableEditor(props: Props) {
  const { root, path = 'contacts.ktable' } = props
  const container = useRef<HTMLDivElement>(null)
  const callbacks = useRef(props); callbacks.current = props
  const scheme = useScheme()
  const live = useRef<EmbedEditor | null>(null)
  useEffect(() => { live.current?.setTheme(kitTheme(scheme)) }, [scheme])
  useEffect(() => {
    const session = crypto.randomUUID(); const owner = `${root}:${path}`
    let editor: EmbedEditor | null = null; let stop: (() => void) | undefined
    let registered = false; let disposed = false
    // Host requests can arrive as soon as the document is registered, before the editor shows it.
    let markReady!: (editor: EmbedEditor) => void
    let markFailed!: (error: unknown) => void
    const ready = new Promise<EmbedEditor>((resolve, reject) => { markReady = resolve; markFailed = reject })
    ready.catch(() => {})
    const storage: StorageProvider = {
      read: async (fileId) => { const file = await FileService.Read(root, fileId); return { bytes: fromBase64(file.bytes ?? ""), version: file.version } },
      stamp: (fileId) => FileService.Stamp(root, fileId),
      info: async (fileId) => { const version = await FileService.Stamp(root, fileId); return version === null ? null : { name: fileId.split('/').pop()!, version } },
      write: async (fileId, bytes, { expectedVersion }) => {
        try { return { version: await FileService.Write(root, fileId, toBase64(bytes), expectedVersion) } }
        catch (error) { if (isConflict(error)) throw new EmbedConflictError(fileId, await FileService.Stamp(root, fileId)); throw error }
      },
      resolveLink: async (fromFileId, link) => {
        try {
          const target = await FileService.ResolveLink(root, fromFileId, link.path || link.name || '')
          const kitId = target.endsWith('.ktable') ? 'kit.table' : target.endsWith('.md') ? 'kit.note' : null
          return { fileId: target, name: target.split('/').pop()!, kitId, version: await FileService.Stamp(root, target), path: target }
        } catch { return null }
      },
      open: async (fileId) => {
        await editor?.save()
        if ((fileId.endsWith('.md') || fileId.endsWith('.ktable')) && callbacks.current.onOpen) await callbacks.current.onOpen(fileId)
        else await invoke('open_external', { root, path: fileId })
        return { opened: true }
      },
      openUrl: async (url) => {
        if (!await confirm(t("Open external link: {url}?", { url }), { title: t("Open link") })) return { opened: false }
        await invoke('open_external', { root, url }); return { opened: true }
      },
    }
    const setup = async () => {
      stop = await listen<DocumentRequest>('document-request', async ({ payload }) => {
        if (payload.session !== session) return
        try {
          const mounted = await ready
          const results = await ordered(mounted, async () => {
            const out: unknown[] = []
            // A host feature's write is the app's own change (no undo step); the agent's runs as the agent's.
            const options = payload.origin === 'system' ? { save: true, origin: 'system' as const, originLabel: payload.originLabel } : { save: true }
            for (const step of payload.steps) out.push((await mounted.commands.run(step.command, step.params ?? {}, options)).result)
            return out
          })
          await DocumentService.Reply(root, payload.id, session, results, '')
        } catch (e) { await DocumentService.Reply(root, payload.id, session, [], String(e)).catch(() => {}) }
      })
      await releases.get(owner); if (disposed) { stop?.(); return }
      await DocumentService.Register(root, path, session); registered = true
      if (disposed) { await DocumentService.Unregister(root, path, session); stop?.(); return }
      const kitId = path.endsWith('.ktable') ? 'kit.table' : 'kit.note'
      const kit = (await kitPackages())[kitId]
      if (!kit) throw new Error(t("The {kit} editor isn't installed.", { kit: kitId }))
      const mounted = await KitionEmbed.mount(container.current!, {
        kit: { id: kit.id, url: kit.url }, file: { id: path, name: path.split('/').pop()! }, storage,
        theme: kitTheme(currentScheme()), locale, shortcuts: ['Cmd+S', 'Cmd+J'], timeoutMs: 60000,
      })
      mounted.on('changed', (change) => callbacks.current.onState?.({ dirty: change.dirty }))
      mounted.on('notify', (notice) => { if (notice.level === 'error') callbacks.current.onError([notice.message, notice.description].filter(Boolean).join(t(': '))) })
      mounted.on('error', (error) => callbacks.current.onError(String(error.message || error)))
      mounted.on('shortcut', (key) => {
        const k = key as { key?: string; meta?: boolean; ctrl?: boolean }
        if ((k.meta || k.ctrl) && k.key?.toLowerCase() === 'j') window.dispatchEvent(new Event('globalcontact-agent-toggle'))
        if ((k.meta || k.ctrl) && k.key?.toLowerCase() === 's') void saveEditors().catch((e) => callbacks.current.onError(String(e)))
      })
      await mounted.ready()
      markReady(mounted)
      editor = mounted
      if (disposed) { mounted.destroy(); return }
      editors.set(path, mounted); live.current = mounted; callbacks.current.onConnection?.(mounted); callbacks.current.onState?.({ dirty: false })
    }
    void setup().catch((error) => { markFailed(error); if (!disposed) callbacks.current.onError(String(error)); if (registered) void DocumentService.Unregister(root, path, session); stop?.() })
    return () => {
      markFailed(new Error(t("Editor closed"))); disposed = true; editors.delete(path); live.current = null; editor?.destroy(); callbacks.current.onConnection?.(null); stop?.()
      if (registered) { const release = DocumentService.Unregister(root, path, session).catch(() => {}); releases.set(owner, release); void release.then(() => { if (releases.get(owner) === release) releases.delete(owner) }) }
    }
  }, [root, path])
  return <div ref={container} className="kit-container" />
}
