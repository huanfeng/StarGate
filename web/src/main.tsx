import '@star/ui/polyfills'
import '@star/ui/styles.css'
import './app.css'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { configureTheme, initAccent, initTheme, setFaviconGlyph } from '@star/ui'
import App from './App'
import { LOGO_GLYPH, STORAGE_PREFIX } from './components/Logo'

configureTheme({ storagePrefix: STORAGE_PREFIX })
setFaviconGlyph({ d: LOGO_GLYPH.d, stroke: LOGO_GLYPH.stroke + 0.3 })
initTheme()
initAccent()
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
