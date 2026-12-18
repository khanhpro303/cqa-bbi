<template>
  <svg viewBox="0 0 152 116" aria-hidden="true" :class="station">
    <defs>
      <linearGradient :id="id + '-edge'">
        <stop stop-color="var(--mid)" />
        <stop offset=".5" stop-color="var(--deep)" />
        <stop offset="1" stop-color="var(--mid)" />
      </linearGradient>
      <linearGradient :id="id + '-glass'" x2=".3" y2="1">
        <stop stop-color="#fff" />
        <stop offset="1" stop-color="var(--pale)" />
      </linearGradient>
      <linearGradient :id="id + '-face'" x2=".65" y2="1">
        <stop stop-color="var(--light)" />
        <stop offset=".58" stop-color="var(--mid)" />
        <stop offset="1" stop-color="var(--deep)" />
      </linearGradient>
      <radialGradient :id="id + '-orb'" cx=".32" cy=".18" r=".83">
        <stop stop-color="var(--pale)" />
        <stop offset=".6" stop-color="var(--mid)" />
        <stop offset="1" stop-color="var(--deep)" />
      </radialGradient>
    </defs>

    <!-- A beveled plinth, shared by all three stations. -->
    <g class="plinth">
      <path d="M14 74v8q0 4 6 7l47 21q9 4 18 0l47-21q6-3 6-7v-8Z" :fill="paint('edge')" />
      <path d="M20 68l47-21q9-4 18 0l47 21q12 6 0 12l-47 21q-9 4-18 0L20 80q-12-6 0-12Z"
        :fill="paint('glass')" stroke="white" stroke-width="1.6" />
      <path d="M27 72l44-20q5-2 10 0l44 20q5 2 0 4L81 96q-5 2-10 0L27 76q-5-2 0-4Z"
        fill="var(--light)" fill-opacity=".18" stroke="var(--mid)" stroke-opacity=".42" />
      <path d="M64 104l5 2q7 3 14 0l5-2" stroke="white" fill="none" stroke-linecap="round" stroke-width="2" />
    </g>

    <g v-if="station === 'group'" class="object">
      <g v-for="(offset, i) in ['translate(45 45) scale(.8)', 'translate(107 45) scale(.8)', 'translate(76 52)']"
        :key="offset" :transform="offset">
        <path d="M-22 24q0-23 22-23t22 23c0 12-44 12-44 0Z" :fill="paint('face')" />
        <circle cy="-13" r="15" :fill="paint('orb')" />
        <path v-if="i !== 2" d="M-22 24q0-23 22-23t22 23c0 12-44 12-44 0Z" fill="white" opacity=".28" />
      </g>
    </g>
    <g v-else-if="station === 'gateway'" class="object shield">
      <path d="M70 5l37 13v26q0 24-36 43l-8-3L34 24l3-6Z" :fill="paint('edge')" />
      <path d="M78 7l34 13v23q0 25-34 44Q44 68 44 43V20Z" :fill="paint('glass')" stroke="#fff" stroke-width="2" />
      <path d="M78 14l28 11v18q0 21-28 37Q50 64 50 43V25Z" :fill="paint('face')" />
      <path d="M78 14L50 25v18q0 21 28 37Z" fill="white" opacity=".14" />
      <path :d="locked ? 'M69 43h18v14H69z M72 43v-6a6 6 0 0 1 12 0v6' : 'M65 45l9 9 18-20'"
        stroke="white" :fill="locked ? 'white' : 'none'" stroke-width="5" stroke-linecap="round" stroke-linejoin="round" />
    </g>
    <g v-else class="object">
      <g v-for="level in [2, 1, 0]" :key="level" :transform="'translate(0 ' + level * 17 + ')'">
        <path d="M34 24v11l42 20 42-20V24Z" :fill="paint('edge')" />
        <path d="M34 24v11l42 20V44Z" fill="var(--deep)" opacity=".55" />
        <path d="M34 24L76 4l42 20-42 20Z" :fill="paint('glass')" stroke="white" stroke-linejoin="round" />
        <path d="M43 33l18 8" stroke="var(--light)" stroke-width="2" stroke-linecap="round" />
        <circle v-for="x in [98, 104, 110]" :key="x" :cx="x" :cy="35+(110-x)*.47" r="1.35" fill="#fff" />
      </g>
      <path d="M63 24q-4-4 3-6 3-7 14-4 5 0 7 4 12 0 10 6-2 4-11 4H68q-7 0-5-4Z" fill="var(--mid)" />
    </g>
  </svg>
</template>

<script setup lang="ts">
import { useId } from 'vue'
defineProps<{ station: 'group' | 'gateway' | 'erp'; locked?: boolean }>()
const id = useId()
const paint = (name: string) => `url(#${id}-${name})`
</script>

<style scoped>
.group { --deep: #1f52ce; --mid: #4784f8; --light: #8ac9ff; --pale: #d9ecff; }
.gateway { --deep: #512ac6; --mid: #8157ed; --light: #c2afff; --pale: #ece4ff; }
.erp { --deep: #006f74; --mid: #0aa69f; --light: #69fff0; --pale: #ccfff8; }
.plinth { filter: drop-shadow(0 4px 5px color-mix(in srgb, var(--deep) 24%, transparent)); }
.object { filter: drop-shadow(0 6px 4px color-mix(in srgb, var(--deep) 30%, transparent)); }
</style>
