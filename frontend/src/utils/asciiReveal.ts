import type { Directive } from 'vue'
import { createAsciiReveal, type AsciiRevealController } from 'ascii-reveal/core'

/**
 * `v-ascii-reveal`: the words of an element decode into place through a grid of
 * characters (the ascii-reveal package). Made for two things:
 *
 *   an answer of a bot      <div v-ascii-reveal>{{ reply }}</div>
 *   a group of scorecards   <ul v-ascii-reveal="!loading">
 *                             <li data-ascii="surface">Label <b data-ascii-value>12</b></li>
 *
 * It plays once when the element appears, and again when the bound value
 * changes; a value of nothing (false, '', null) means "not there yet". What is
 * further down the page plays when it is scrolled to, each scorecard by itself.
 * With `.chat` it does not: that would disturb who reads back. In scorecards, a
 * `data-ascii-value` that changes later decodes alone.
 *
 * The real text stays in the page all the time, so copying, screen readers and
 * tests see nothing of it. Nothing plays under `prefers-reduced-motion`. While
 * it plays there is one more child at the end of the element: put it on an
 * element whose styles do not ask for `:last-child`.
 */
interface State {
  frame: number
  /** When it stops waiting for a dialog that opens. */
  until: number
  /** Scrolling back to it plays nothing. */
  chat: boolean
  /** The whole element waits for its turn. */
  whole: boolean
  /** Numbers that changed, and what was scrolled to. */
  parts: Set<Element>
  playing: number
  reveal?: AsciiRevealController
  position: string
  numbers?: MutationObserver
  arrival?: IntersectionObserver
}

const states = new WeakMap<HTMLElement, State>()
const VALUE = '[data-ascii-value]'
const CARD = '[data-ascii="surface"]'
const WAIT = 'data-ascii-wait'
/** What the package marks hidden text and cards with. */
const HELD = ['data-ar-t', 'data-ar-tc', 'data-ar-m', 'data-ar-s', 'data-ar-f']
/** Milliseconds. A dialog takes about 250 to open, the newest bubbles of a conversation up to 620. */
const MAX_WAIT = 750
/** Every character is measured: a text longer than a few screens is shown as it is. */
const MAX_TEXT = 12_000

let drawable: boolean | undefined
const canDraw = () => (drawable ??= typeof ResizeObserver !== 'undefined' && !!document.createElement('canvas').getContext?.('2d'))
const calm = () => !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

/** False while a dialog grows to its size: what is measured then lands in the wrong place. */
function isStill(el: HTMLElement): boolean {
  const width = el.offsetWidth // a whole number, so a short word is up to half a pixel off
  if (!width) return true
  return Math.abs(el.getBoundingClientRect().width - width) <= Math.max(0.6, width * 0.01) && getComputedStyle(el).visibility !== 'hidden'
}
/** Inside the window, and inside every box around it that scrolls. */
function isOnScreen(el: Element): boolean {
  const box = el.getBoundingClientRect()
  if (!box.width || box.bottom <= 0 || box.right <= 0 || box.top >= window.innerHeight || box.left >= window.innerWidth) return false
  for (let around = el.parentElement; around && around !== document.body; around = around.parentElement) {
    if (around.scrollHeight <= around.clientHeight || !/auto|scroll/.test(getComputedStyle(around).overflowY)) continue
    const frame = around.getBoundingClientRect()
    if (box.top >= frame.bottom || box.bottom <= frame.top) return false
  }
  return true
}

function stop(el: HTMLElement, state: State) {
  if (!state.reveal) return
  state.reveal.destroy()
  state.reveal = undefined
  state.playing = 0
  el.style.position = state.position
  // Text must never stay hidden, whatever went wrong while drawing.
  for (const name of HELD) for (const held of [el, ...el.querySelectorAll(`[${name}]`)]) held.removeAttribute(name)
}

function play(el: HTMLElement, state: State, parts: Element[]) {
  // New text may have thrown out what the package draws on, so the whole element starts afresh.
  if (parts[0] === el) stop(el, state)
  if (!state.reveal) {
    state.position = el.style.position
    state.reveal = createAsciiReveal(el)
  }
  const reveal = state.reveal
  state.playing++
  const origin = parts[0] === el ? 'top-left' : 'center'
  void Promise.all(parts.map(within => reveal.reveal({ within, origin }))).catch(() => { /* The text shows as it is. */ }).finally(() => {
    if (state.reveal === reveal && --state.playing === 0) stop(el, state)
  })
}

function next(el: HTMLElement, state: State) {
  // Before the next paint, and after whatever scrolls to the new message.
  state.frame ||= requestAnimationFrame(() => {
    state.frame = 0
    turn(el, state)
  })
}

/** Plays what is further down once it is scrolled to. */
function wait(el: HTMLElement, state: State, parts: Element[]) {
  if (!parts.length || state.chat || typeof IntersectionObserver === 'undefined') return
  state.arrival = new IntersectionObserver(entries => {
    for (const { isIntersecting, target } of entries) {
      if (!isIntersecting) continue
      state.arrival?.unobserve(target)
      state.parts.add(target)
    }
    if (state.parts.size) next(el, state)
  }, { rootMargin: '0px 0px -48px 0px' })
  for (const part of parts) state.arrival.observe(part)
}

function watchNumbers(el: HTMLElement, state: State) {
  if (state.numbers || !el.querySelector(VALUE)) return
  state.numbers = new MutationObserver(records => {
    for (const { target } of records) {
      const value = (target instanceof Element ? target : target.parentElement)?.closest(VALUE)
      // A dash stands for a number that is still loading.
      if (value && el.contains(value) && /[\p{L}\p{N}]/u.test(value.textContent ?? '')) state.parts.add(value)
    }
    if (state.parts.size && !calm()) next(el, state)
  })
  state.numbers.observe(el, { childList: true, characterData: true, subtree: true })
}

function turn(el: HTMLElement, state: State) {
  state.until ||= performance.now() + MAX_WAIT
  if (!isStill(el) && performance.now() < state.until) {
    if (state.whole) el.setAttribute(WAIT, '')
    next(el, state)
    return
  }
  el.removeAttribute(WAIT)
  state.until = 0
  let parts = [...state.parts].filter(part => el.contains(part) && isOnScreen(part))
  state.parts.clear()
  if (state.whole) {
    state.whole = false
    state.arrival?.disconnect()
    watchNumbers(el, state)
    if ((el.textContent?.length ?? 0) > MAX_TEXT) return
    const cards = el.querySelectorAll(CARD)
    const units = cards.length ? [...cards] : [el]
    const later = units.filter(unit => !isOnScreen(unit))
    wait(el, state, later)
    parts = later.length < units.length ? [el] : []
  }
  if (parts.length) play(el, state, parts.filter(part => !parts.some(other => other !== part && other.contains(part))))
}

function start(el: HTMLElement, chat = false) {
  if (calm() || !canDraw()) return
  let state = states.get(el)
  if (!state) states.set(el, (state = { frame: 0, until: 0, chat, whole: true, parts: new Set(), playing: 0, position: '' }))
  state.whole = true
  next(el, state)
}

export const vAsciiReveal: Directive<HTMLElement, unknown, 'chat'> = {
  mounted(el, { value, modifiers }) {
    // Without a value it is there from the start.
    if (value === undefined || value) start(el, modifiers.chat)
  },
  updated(el, { value, oldValue, modifiers }) {
    if (value && value !== oldValue) start(el, modifiers.chat)
  },
  beforeUnmount(el) {
    const state = states.get(el)
    if (!state) return
    states.delete(el)
    cancelAnimationFrame(state.frame)
    state.numbers?.disconnect()
    state.arrival?.disconnect()
    stop(el, state)
  },
}
