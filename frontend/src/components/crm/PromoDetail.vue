<script setup lang="ts">
/** Everything about one program: when, for whom, and each rule read from "buy" to "get". */
import { computed, useId } from 'vue'
import PromoProductGrid from './PromoProductGrid.vue'
import { countPromotionParentSKUs, type PromotionProducts } from './promotion-products'
import {
  applicationNotes, asksPurchase, boughtSKUs, describeAudience, describePurchase, discountSKUs, formatMoney, formatNumber, formatValidity,
  givesDiscount, givesGift, needsCheck, toneColors, type Category, type Condition, type Program, type Timing,
} from './promotions'

const props = defineProps<{
  program: Program
  category: Category
  timing: Timing
  pending: boolean
  webDealer: boolean
  products?: PromotionProducts
  productView: 'sku' | 'parent'
  /** The list is already for one dealer, so whom it is for is known. */
  hideAudience: boolean
  canEdit: boolean
  /** Reviewing needs a fresh list and nothing else running. */
  reviewDisabled: boolean
  editDisabled: boolean
}>()
const emit = defineEmits<{ review: []; edit: [] }>()

const titleId = useId()
const rules = computed(() => props.program.conditions ?? [])
const notes = computed(() => applicationNotes(props.program, props.webDealer))
const state = computed(() => {
  if (props.pending) return props.program.source_status === 'inactive'
    ? { label: 'Chưa bật trên CDP', look: 'is-quiet' }
    : { label: 'Chờ duyệt', look: 'is-warning' }
  if (props.timing.phase === 'upcoming') return { label: 'Sắp áp dụng', look: 'is-info' }
  if (props.timing.phase === 'ended') return { label: 'Đã hết hạn', look: 'is-quiet' }
  return { label: 'Đang hiệu lực', look: 'is-success is-live' }
})
/** One rule has the pane to itself; several share it. */
const gridRows = computed(() => rules.value.length > 1 ? 2 : rules.value[0]?.buy_slots?.length ? 3 : 4)

const parentCounts = computed(() => {
  if (props.productView !== 'parent') return undefined
  const count = (pick: (rule: Condition) => string[]) => countPromotionParentSKUs(rules.value.flatMap(pick), props.products)
  return { buy: count(boughtSKUs), gift: count(rule => rule.gift_skus ?? []), discount: count(discountSKUs) }
})
const shelf = computed(() => ({ products: props.products, names: props.program.sku_names, rows: gridRows.value }))
const reward = (rule: Condition) => givesGift(rule) || givesDiscount(rule) || needsCheck(rule)
const discountText = (rule: Condition) => {
  const what = rule.discount_value
    ? `Giảm ${rule.discount_type === 'percent' ? `${formatNumber(rule.discount_value)}%` : formatMoney(rule.discount_value)}`
    : 'Giảm theo sản phẩm'
  return rule.discount_quantity ? `${what} cho tối đa ${formatNumber(rule.discount_quantity)} món` : what
}
</script>

<template>
  <article class="promo-detail" :class="`is-${category.tone}`" :style="{ '--promo-tone': toneColors[category.tone] }" :aria-labelledby="titleId">
    <header class="head">
      <div class="badges">
        <span class="kind"><v-icon size="16" aria-hidden="true">{{ category.icon }}</v-icon>{{ category.label }}</span>
        <code>{{ program.program_code }}</code>
        <span class="cqa-pill" :class="state.look">{{ state.label }}</span>
      </div>
      <h3 :id="titleId">{{ program.program_name }}</h3>
      <v-btn v-if="pending && rules.length" color="primary" variant="flat" class="action text-none" prepend-icon="mdi-check-decagram-outline"
        :disabled="reviewDisabled" @click="emit('review')">
        Duyệt cho đại lý
      </v-btn>
      <v-btn v-else-if="!pending && canEdit" icon="mdi-pencil-outline" size="small" variant="tonal" class="action"
        :aria-label="`Sửa phạm vi ${program.program_code}`" :title="`Sửa phạm vi ${program.program_code}`" :disabled="editDisabled"
        @click="emit('edit')" />

      <ul class="facts">
        <li>
          <v-icon size="18" aria-hidden="true">mdi-calendar-range</v-icon>
          <span>
            <span class="fact">{{ formatValidity(program) }}</span>
            <span class="aside" :class="{ 'is-urgent': timing.urgent }">{{ timing.text }}</span>
          </span>
        </li>
        <li v-if="!hideAudience && program.audience">
          <v-icon size="18" aria-hidden="true">mdi-store-outline</v-icon>
          <span>
            <span class="fact">{{ describeAudience(program) }}</span>
            <span v-if="webDealer && program.audience_unmapped" class="aside is-urgent">Chưa ánh xạ được mã khách hàng từ Web Dealer</span>
          </span>
        </li>
      </ul>
      <ul v-if="notes.length" class="notes" aria-label="Cách áp dụng">
        <li v-for="note in notes" :key="note.label" class="cqa-pill" :class="note.warn ? 'is-warning' : 'is-quiet'">{{ note.label }}</li>
      </ul>
    </header>

    <ul v-if="rules.length" class="rules" aria-label="Điều kiện áp dụng">
      <li v-for="(rule, index) in rules" :key="index" class="rule" :style="{ '--index': index }">
        <div v-if="rules.length > 1 || rule.condition_code" class="rule-head">
          <span>Mức {{ index + 1 }}</span>
          <code v-if="rule.condition_code">{{ rule.condition_code }}</code>
        </div>
        <div class="flow" :class="{ 'is-single': !reward(rule) || !(asksPurchase(rule) || rule.min_invoice_amount), 'has-slots': rule.buy_slots?.length, 'is-order': !boughtSKUs(rule).length }">
          <section v-if="asksPurchase(rule) || rule.min_invoice_amount" class="side">
            <h4 v-if="rule.min_invoice_amount">Đơn từ {{ formatMoney(rule.min_invoice_amount) }}</h4>
            <h4 v-if="asksPurchase(rule)">{{ describePurchase(rule, webDealer) }}</h4>
            <div v-if="rule.buy_slots?.length" class="slots">
              <template v-for="(slot, slotIndex) in rule.buy_slots" :key="slotIndex">
                <v-icon v-if="slotIndex" size="18" class="plus" aria-hidden="true">mdi-plus</v-icon>
                <div class="slot">
                  <span class="slot-name">Nhóm {{ slotIndex + 1 }}</span>
                  <PromoProductGrid :skus="slot" :label="`Sản phẩm mua nhóm ${slotIndex + 1}`" v-bind="shelf" :parent-counts="parentCounts?.buy" />
                </div>
              </template>
            </div>
            <PromoProductGrid v-else-if="rule.buy_skus?.length" :skus="rule.buy_skus" label="Sản phẩm mua" v-bind="shelf" :parent-counts="parentCounts?.buy" />
          </section>

          <section v-if="reward(rule)" class="side is-reward">
            <span class="arrow" aria-hidden="true"><v-icon size="18">mdi-arrow-right</v-icon></span>
            <template v-if="givesGift(rule)">
              <h4>
                <v-icon size="18" aria-hidden="true">mdi-gift-outline</v-icon>
                <span v-if="rule.gift_quantity && (rule.gift_skus?.length ?? 0) <= 1">Tặng {{ formatNumber(rule.gift_quantity) }} món</span>
                <span v-else>Quà tặng<template v-if="rule.gift_quantity"> · Số lượng theo thể lệ {{ formatNumber(rule.gift_quantity) }}</template></span>
              </h4>
              <PromoProductGrid v-if="rule.gift_skus?.length" :skus="rule.gift_skus" label="Quà tặng" v-bind="shelf" :parent-counts="parentCounts?.gift" />
            </template>
            <template v-if="givesDiscount(rule)">
              <h4><v-icon size="18" aria-hidden="true">mdi-sale-outline</v-icon><span>{{ discountText(rule) }}</span></h4>
              <PromoProductGrid v-if="discountSKUs(rule).length" :skus="discountSKUs(rule)" label="Sản phẩm giảm giá" v-bind="shelf"
                :discounts="rule.discount_percent_by_sku" :parent-counts="parentCounts?.discount" />
            </template>
            <div v-if="needsCheck(rule)" class="checks">
              <span v-if="rule.gift_stock_state === 'unavailable'" class="cqa-pill is-error">Quà đang hết hàng</span>
              <span v-else-if="rule.gift_stock_state === 'unknown'" class="cqa-pill is-warning">Chưa xác minh tồn quà</span>
              <span v-if="rule.requires_confirmation" class="cqa-pill is-warning">Cần xác nhận</span>
            </div>
          </section>
        </div>
      </li>
    </ul>
    <p v-else class="cqa-empty">
      <v-icon size="30" aria-hidden="true">mdi-text-box-remove-outline</v-icon>
      {{ pending ? 'Chưa có thể lệ đủ để duyệt.' : 'Chương trình chưa có thể lệ.' }}
    </p>
  </article>
</template>

<style scoped>
.promo-detail { --accent: color-mix(in srgb, rgb(var(--promo-tone)) 78%, rgb(var(--v-theme-on-surface))); container: promo-detail / inline-size; }
ul { margin: 0; padding: 0; list-style: none; }
h3, h4 { margin: 0; }
code { padding: 2px 7px; border-radius: 6px; background: rgba(var(--v-theme-on-surface), .07); font-size: .75rem; font-weight: 600; }

.head {
  display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 8px 16px; padding: 18px 22px 16px; border-bottom: 1px solid var(--cqa-line);
  background: radial-gradient(120% 160% at 0 0, rgba(var(--promo-tone), .15), rgba(var(--promo-tone), .03) 62%, transparent);
}
.head > * { grid-column: 1 / -1; }
.badges { grid-column: 1; display: flex; align-items: center; flex-wrap: wrap; gap: 6px 8px; }
.action { grid-area: 1 / 2 / span 2; align-self: start; letter-spacing: normal; }
.kind { display: inline-flex; align-items: center; gap: 5px; color: var(--accent); font-size: .8125rem; font-weight: 650; }
h3 { grid-column: 1; font-size: 1.1875rem; font-weight: 700; line-height: 1.35; letter-spacing: -.01em; text-wrap: balance; overflow-wrap: anywhere; }
.facts { display: flex; flex-wrap: wrap; gap: 10px 32px; margin-top: 4px; }
.facts li { display: flex; gap: 8px; min-width: 0; max-width: 100%; font-size: .8125rem; line-height: 1.45; }
.facts .v-icon { flex: none; margin-top: 1px; color: var(--accent); }
.fact { display: block; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.aside { display: block; color: var(--cqa-muted); }
.is-urgent { color: color-mix(in srgb, rgb(var(--v-theme-warning)) 55%, rgb(var(--v-theme-on-surface))); font-weight: 600; }
.notes { display: flex; flex-wrap: wrap; gap: 6px; }

.rules { display: grid; gap: 14px; padding: 18px 22px 22px; }
.rule { overflow: hidden; border: 1px solid var(--cqa-line); border-radius: 14px; animation: rise .4s cubic-bezier(.2, .8, .2, 1) backwards; animation-delay: calc(var(--index) * 50ms); }
@keyframes rise { from { opacity: 0; transform: translateY(10px); } }
.rule-head { display: flex; align-items: center; gap: 8px; padding: 8px 16px; border-bottom: 1px solid var(--cqa-line); background: var(--cqa-tint); font-size: .8125rem; font-weight: 650; color: var(--cqa-muted); }
.flow { display: grid; grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr); }
.flow.has-slots { grid-template-columns: minmax(0, 1.9fr) minmax(0, 1fr); }
/* Nothing to buy by name, only an amount: the room goes to what comes with it. */
.flow.is-order { grid-template-columns: minmax(0, 1fr) minmax(0, 2fr); }
.flow.is-single { grid-template-columns: minmax(0, 1fr); }
.side { display: grid; align-content: start; gap: 10px; min-width: 0; padding: 14px 24px 16px 16px; }
h4 { display: flex; align-items: center; gap: 6px; font-size: .875rem; font-weight: 650; line-height: 1.4; font-variant-numeric: tabular-nums; }
.is-reward { position: relative; padding-inline: 28px 16px; border-inline-start: 1px dashed rgba(var(--promo-tone), .4); background: rgba(var(--promo-tone), .06); }
.is-reward h4 { color: var(--accent); }
.is-single .is-reward { padding-inline-start: 16px; border-inline-start: 0; }
.arrow {
  position: absolute; top: 10px; left: -15px; display: grid; place-items: center; width: 30px; height: 30px; border-radius: 50%;
  background: color-mix(in srgb, rgb(var(--promo-tone)) 84%, #000); color: #fff; box-shadow: 0 0 0 4px rgb(var(--v-theme-surface));
}
.is-single .arrow { display: none; }
.rule:hover .arrow .v-icon { animation: nudge .7s cubic-bezier(.2, .8, .2, 1); }
@keyframes nudge { 40% { transform: translateX(4px); } }
.slots { display: flex; flex-wrap: wrap; gap: 12px 10px; }
.slot { flex: 1 1 190px; display: grid; align-content: start; gap: 6px; min-width: 0; padding: 10px 12px 12px; border-radius: 12px; background: var(--cqa-tint); }
.slot-name { font-size: .75rem; font-weight: 600; color: var(--cqa-muted); }
.plus { align-self: center; color: var(--accent); }
.checks { display: flex; flex-wrap: wrap; gap: 6px; }

/* No room side by side: what you get comes under what you buy. */
@container promo-detail (max-width: 560px) {
  .head { padding: 16px; }
  .rules { padding: 14px; }
  .flow, .flow.has-slots, .flow.is-order { grid-template-columns: minmax(0, 1fr); }
  .slot, .plus { flex-basis: 100%; }
  .side { padding: 14px; }
  .is-reward { padding-top: 24px; border-inline-start: 0; border-top: 1px dashed rgba(var(--promo-tone), .4); }
  .is-single .is-reward { padding-top: 14px; border-top: 0; }
  .arrow { top: -15px; left: 14px; rotate: 90deg; }
}
@media (prefers-reduced-motion: reduce) {
  .rule, .rule:hover .arrow .v-icon { animation: none; }
}
</style>
