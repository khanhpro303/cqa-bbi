/** The few colors of the Service Quality page that are not in the theme, as `r, g, b`. */
const OUTSIDE_THEME: Record<string, string> = {
  teal: '0, 150, 136',
  indigo: '63, 81, 181',
  'deep-purple': '103, 58, 183',
  grey: 'var(--v-theme-on-surface)',
}

/** A Vuetify color name as the `--tone` that the shared surfaces read (styles/surfaces.css). */
export const toneOf = (color: string) => OUTSIDE_THEME[color] ?? `var(--v-theme-${color})`
