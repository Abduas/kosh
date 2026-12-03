import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { dehydrate } from '@tanstack/react-query'
import { PersistQueryClientProvider } from '@tanstack/react-query-persist-client'
import { App } from './App'
import { ErrorBoundary } from './components/ErrorBoundary'
import { nativeFeel } from './lib/native'
import { CACHE_BUSTER, CACHE_KEY, clearLocalData, dehydrateOptions, persister, queryClient } from './lib/queries'
import { clearParam } from './lib/router'
import './styles.css'

nativeFeel()

// Back from Google sign-in, possibly as someone else on a shared phone: drop
// the previous person's saved data before it's shown.
if (new URLSearchParams(location.search).has('signedIn')) {
  clearLocalData()
  clearParam('signedIn')
}

// The persister saves at most once a second. When the app is hidden or closed,
// save right away so the next launch never starts from older data.
function saveNow() {
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify({ buster: CACHE_BUSTER, timestamp: Date.now(), clientState: dehydrate(queryClient, dehydrateOptions) }))
  } catch {}
}
document.addEventListener('visibilitychange', () => document.visibilityState === 'hidden' && saveNow())
window.addEventListener('pagehide', saveNow)

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <PersistQueryClientProvider
      client={queryClient}
      persistOptions={{ persister, maxAge: 1000 * 60 * 60 * 24 * 7, buster: CACHE_BUSTER, dehydrateOptions }}
      // Show the saved copy instantly, then refresh everything from the server.
      onSuccess={() => queryClient.invalidateQueries()}
    >
      <ErrorBoundary>
        <App />
      </ErrorBoundary>
    </PersistQueryClientProvider>
  </StrictMode>,
)

if ('serviceWorker' in navigator && import.meta.env.PROD) {
  window.addEventListener('load', () => navigator.serviceWorker.register('/sw.js').catch(() => {}))
}

// An installed app on iPhone resumes instead of restarting, so it can run an
// old version for days. Coming back after a while, it checks whether a new
// one is out (the page names a different main script) and reloads into it,
// unless a sheet is open: then someone is in the middle of something.
if (import.meta.env.PROD) {
  const current = (doc: Document) => doc.querySelector<HTMLScriptElement>('script[type="module"][src*="/assets/"]')?.getAttribute('src') ?? ''
  const running = current(document)
  let hiddenAt = 0
  document.addEventListener('visibilitychange', async () => {
    if (document.visibilityState === 'hidden') {
      hiddenAt = Date.now()
      return
    }
    if (!running || !hiddenAt || Date.now() - hiddenAt < 30_000 || !navigator.onLine) return
    try {
      const html = await fetch('/', { cache: 'no-store' }).then((r) => (r.ok ? r.text() : ''))
      const latest = current(new DOMParser().parseFromString(html, 'text/html'))
      if (latest && latest !== running && !document.querySelector('[role="dialog"]')) {
        saveNow()
        location.reload()
      }
    } catch {}
  })
}
