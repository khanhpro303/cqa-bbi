import { Chart } from 'chart.js'

// Chart.js draws its text on a canvas, which CSS cannot reach: it needs the
// app font by name, and a redraw once the font file has arrived. Every
// component that imports chart.js imports this module too.
const family = getComputedStyle(document.documentElement).getPropertyValue('--cqa-font').trim()

if (family) {
  Chart.defaults.font.family = family
  document.fonts?.load(`1em ${family}`).then(
    () => Object.values(Chart.instances).forEach(chart => chart.update('none')),
    () => { /* The fallback font stays. */ },
  )
}
