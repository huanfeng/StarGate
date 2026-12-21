import { installPolyfills } from './shared/lib/polyfills'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import { LOGO_PATH, LOGO_STROKE } from './components/Logo'
import { setFaviconGlyph } from './shared/lib/favicon'
import { initAccent, initTheme } from './shared/lib/theme'
import './shared/styles.css'
import './app.css'

installPolyfills()
setFaviconGlyph({ d: LOGO_PATH, stroke: LOGO_STROKE + 0.3 })
initTheme()
initAccent()
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
