<template>
  <v-dialog :model-value="modelValue" max-width="680" @update:model-value="value => emit('update:modelValue', value)">
    <v-card v-if="shipment" class="share-dialog">
      <v-card-title class="d-flex align-center ga-2">
        <v-icon color="primary">mdi-image-outline</v-icon>
        <span>{{ t('dropship_share_title') }}</span>
        <v-spacer />
        <v-btn icon="mdi-close" variant="text" size="small" :aria-label="t('dropship_share_close')" @click="emit('update:modelValue', false)" />
      </v-card-title>
      <v-card-subtitle class="share-dialog__help">{{ t('dropship_share_help') }}</v-card-subtitle>
      <!-- Actions sit above the card so nothing covers it in a screenshot. -->
      <v-card-actions class="share-dialog__actions">
        <v-btn variant="text" prepend-icon="mdi-robot-outline" :title="t('dropship_share_link_help')" data-testid="share-copy-link" @click="copyLink">
          {{ t('dropship_share_copy_link') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="tonal" prepend-icon="mdi-text-box-outline" data-testid="share-copy-text" @click="copyText">
          {{ t('dropship_share_copy_text') }}
        </v-btn>
        <v-btn variant="tonal" prepend-icon="mdi-content-copy" :loading="busy === 'copy'" :disabled="!!busy || !cardReady" data-testid="share-copy-image" @click="copyImage">
          {{ t('dropship_share_copy_image') }}
        </v-btn>
        <v-btn color="primary" variant="flat" prepend-icon="mdi-download" :loading="busy === 'download'" :disabled="!!busy || !cardReady" data-testid="share-download" @click="download">
          {{ t('dropship_share_download') }}
        </v-btn>
      </v-card-actions>
      <v-card-text class="share-dialog__stage">
        <v-alert v-if="shipment.sandbox" type="warning" variant="tonal" density="compact" class="mb-3">
          {{ t('dropship_share_sandbox_help') }}
        </v-alert>
        <div ref="stage" class="share-dialog__card">
          <ShipmentShareCard :shipment="shipment" :catalog="catalog" :events="events" :events-loaded="loaded" @ready="value => cardReady = value" />
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ShipmentShareCard from './ShipmentShareCard.vue'
import {
  brandOf, customerDetails, formatTime, localized, phaseInfo, trackingNumber,
  type Shipment, type ShippingCatalog,
} from './shipping'
import { useShipmentEvents } from './useShipmentEvents'

// The customer card of one shipment, ready to send: as a picture (copied or
// downloaded), as text, or as a link that opens this card for an AI or a
// browser task to screenshot.
const props = defineProps<{
  modelValue: boolean
  shipment: Shipment | null
  catalog: ShippingCatalog
  baseUrl: string
  // This page's address with the shipment's code: it opens this dialog.
  link: string
}>()
const emit = defineEmits<{ 'update:modelValue': [boolean]; notify: [text: string, color?: string] }>()
const { t, locale } = useI18n()

const stage = ref<HTMLElement | null>(null)
const busy = ref<'' | 'copy' | 'download'>('')
// The picture waits until the card has its timeline and map.
const cardReady = ref(false)
const { events, loaded } = useShipmentEvents(() => props.baseUrl, () => props.modelValue ? props.shipment : null)
const code = computed(() => props.shipment ? trackingNumber(props.shipment) : '')

function card() {
  return stage.value?.querySelector<HTMLElement>('[data-capture="shipment-share-card"]') ?? null
}

// The picture library copies an SVG as it is, without its stylesheet: the
// map's colours are written onto its shapes first (the same values, so the
// page looks no different).
const svgStyles = ['fill', 'fill-opacity', 'stroke', 'stroke-opacity', 'stroke-width', 'stroke-dasharray', 'stroke-linecap', 'stroke-linejoin', 'opacity']

function bakeSvgStyles(root: HTMLElement) {
  for (const shape of root.querySelectorAll<SVGGraphicsElement>('svg path, svg circle, svg rect, svg polyline, svg polygon, svg line')) {
    const style = getComputedStyle(shape)
    for (const name of svgStyles) {
      const value = style.getPropertyValue(name)
      if (value) shape.setAttribute(name, value)
    }
  }
}

async function picture(): Promise<Blob> {
  const node = card()
  if (!node) throw new Error('card not shown')
  bakeSvgStyles(node)
  const { toBlob } = await import('html-to-image')
  const blob = await toBlob(node, { pixelRatio: 2, cacheBust: true })
  if (!blob) throw new Error('no picture')
  return blob
}

async function download() {
  busy.value = 'download'
  try {
    const url = URL.createObjectURL(await picture())
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `van-don-${code.value.replace(/[^\p{L}\p{N}_-]+/gu, '-') || 'cqa'}.png`
    anchor.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch {
    emit('notify', t('dropship_share_image_failed'), 'error')
  } finally {
    busy.value = ''
  }
}

async function copyImage() {
  if (typeof ClipboardItem === 'undefined' || !navigator.clipboard?.write) {
    await download()
    return
  }
  busy.value = 'copy'
  try {
    // The picture is passed as a promise so Safari keeps the click's
    // permission while it is drawn.
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': picture() })])
    emit('notify', t('dropship_share_copied'))
  } catch {
    emit('notify', t('dropship_share_image_failed'), 'error')
  } finally {
    busy.value = ''
  }
}

// The same customer-safe facts as the card, as a message.
function summary() {
  const shipment = props.shipment
  if (!shipment) return ''
  const info = phaseInfo(props.catalog, shipment.phase)
  const phase = shipment.state === 'created' && info ? localized(info, locale.value) : ''
  const status = [phase, shipment.status_label].filter((value, index, all) => value && all.indexOf(value) === index).join(' – ')
  const carrier = shipment.carrier_name || brandOf(props.catalog, shipment.carrier_key)?.name || shipment.provider
  const open = customerDetails(props.catalog, shipment.details)
  const route = [shipment.route?.from?.name, shipment.route?.to?.name].filter(Boolean).join(' → ')
  const expected = info?.terminal ? '' : String(open.expected ?? '').trim()
  const updated = formatTime(shipment.status_at || shipment.updated_at, locale.value)
  const tracking = /^https:\/\//.test(shipment.tracking_url || '') ? shipment.tracking_url : ''
  return [
    shipment.sandbox && t('dropship_share_sandbox'),
    t('dropship_share_text_title', { code: trackingNumber(shipment), carrier }),
    status && t('dropship_share_text_status', { value: status }),
    route && t('dropship_share_text_route', { value: route }),
    expected && t('dropship_share_text_expected', { value: expected }),
    updated && t('dropship_share_text_updated', { value: updated }),
    tracking && t('dropship_share_text_track', { value: tracking }),
  ].filter(Boolean).join('\n')
}

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', t('dropship_share_copied'))
  } catch {
    emit('notify', t('dropship_share_copy_failed'), 'error')
  }
}

function copyText() {
  void copy(summary())
}

function copyLink() {
  void copy(props.link)
}

defineExpose({ summary })
</script>

<style scoped>
.share-dialog__help {
  white-space: normal;
}

.share-dialog__stage {
  background:
    radial-gradient(circle at 20% 0%, rgba(var(--v-theme-primary), 0.06), transparent 50%),
    rgba(var(--v-theme-on-surface), 0.03);
}

.share-dialog__card {
  display: flex;
  justify-content: center;
  padding: 8px 0;
}

.share-dialog__actions {
  flex-wrap: wrap;
  gap: 6px;
  padding: 4px 16px 12px;
}
</style>
