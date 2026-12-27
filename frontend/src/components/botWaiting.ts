/** How bright each dot of BotWaiting.vue is, from 0 to 1, at a moment (seconds). */
type Figure = (time: number, x: number, y: number, columns: number, rows: number) => number

/** A soft line: 1 on it, nothing a row away. */
const line = (distance: number) => Math.exp(-(distance * distance) / 0.45)

const strand = (time: number, x: number, rows: number, phase: number) =>
  (rows - 1) / 2 * (1 + Math.sin(x * 0.72 - time * 4.6 + phase))

const wave: Figure = (time, x, y, _, rows) => line(y - strand(time, x, rows, 0))
const strands: Figure = (time, x, y, _, rows) => Math.max(line(y - strand(time, x, rows, 0)), 0.6 * line(y - strand(time, x, rows, Math.PI)))
/** Winds through the rows, there and back, with a tail. */
const comet: Figure = (time, x, y, columns, rows) => {
  const all = columns * rows
  const place = y * columns + (y % 2 ? columns - 1 - x : x)
  const behind = (((time * all * 0.62 - place) % all) + all) % all
  return Math.exp(-behind / (columns * 0.55))
}
const ripple: Figure = (time, x, y, columns, rows) => {
  const far = Math.hypot((x - (columns - 1) / 2) * 0.8, y - (rows - 1) / 2)
  return Math.max(0, Math.sin(time * 5.4 - far * 1.25)) ** 2
}

export const FIGURES: readonly Figure[] = [wave, comet, ripple, strands]
/** How long a figure stays, and how much of that it takes to turn into the next one. */
export const STAY = 2.8
const TURN = 0.6

export const light: Figure = (time, ...place) => {
  const count = Math.floor(time / STAY)
  const into = Math.max(0, (time - count * STAY - (STAY - TURN)) / TURN)
  const now = FIGURES[count % FIGURES.length]!(time, ...place)
  return into ? now * (1 - into) + FIGURES[(count + 1) % FIGURES.length]!(time, ...place) * into : now
}
