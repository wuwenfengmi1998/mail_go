;(function () {
  var themes = ['emerald', 'indigo', 'orange', 'blue']
  var theme = localStorage.getItem('mailgo-theme')
  var mode = localStorage.getItem('mailgo-mode') || 'system'
  document.documentElement.dataset.theme =
    themes.indexOf(theme) >= 0 ? theme : 'emerald'
  if (mode !== 'light' && mode !== 'dark') {
    mode = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  }
  document.documentElement.dataset.mode = mode
})()
