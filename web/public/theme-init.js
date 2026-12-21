// 在首帧前套用主题,避免深色模式下闪白(前缀与 src/components/Logo.tsx 的 STORAGE_PREFIX 一致)
try {
  var t = localStorage.getItem('stargate-theme') || 'system'
  var dark = t === 'dark' || (t === 'system' && matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
  var a = localStorage.getItem('stargate-accent')
  if (a && a !== 'blue') document.documentElement.setAttribute('data-accent', a)
} catch (e) {}
