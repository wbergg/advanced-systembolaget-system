<script setup lang="ts">
import { computed } from 'vue'
import { formatDate, releaseText } from '../utils/release'

// Shows when a product goes on sale. Renders nothing once it has.
const props = defineProps<{ date?: string }>()

const text = computed(() => releaseText(props.date))
const title = computed(() =>
  `Not released yet, on sale from ${formatDate(props.date!, { day: 'numeric', month: 'long', year: 'numeric' })}`)
</script>

<template>
  <span v-if="text" class="badge-upcoming" :title="title"><i class="pi pi-clock"></i> {{ text }}</span>
</template>

<style scoped>
.badge-upcoming {
  display: inline-block;
  background: var(--warning-light);
  color: #8a4700; /* --warning is too light to read on --warning-light */
  padding: 2px 8px;
  border-radius: 12px;
  font-size: 0.7rem;
  font-weight: 600;
  white-space: nowrap;
}

.badge-upcoming .pi {
  font-size: 0.65rem;
}
</style>
