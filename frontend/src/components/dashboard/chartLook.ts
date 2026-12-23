/** Ink of the charts drawn on a canvas, which CSS cannot reach: one look for light, one for dark. */
export function chartLook(dark: boolean) {
  const text = dark ? '#c2c6d0' : '#566171'
  return {
    text,
    tooltip: { backgroundColor: '#192332', padding: 10, caretPadding: 5, bodySpacing: 5 },
    x: {
      grid: { display: false },
      border: { display: false },
      ticks: { autoSkip: true, maxRotation: 0, maxTicksLimit: 7, autoSkipPadding: 10, color: text, padding: 8, font: { size: 11 } },
    },
    y: {
      beginAtZero: true,
      border: { display: false },
      grid: { color: dark ? '#ffffff20' : '#172d4619', drawTicks: false },
      ticks: { color: text, maxTicksLimit: 5, precision: 0, padding: 8, font: { size: 11 } },
    },
  }
}
