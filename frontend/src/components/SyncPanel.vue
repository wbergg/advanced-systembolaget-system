<script setup lang="ts">
import { ref, watch, onMounted } from 'vue'
import Select from 'primevue/select'
import InputText from 'primevue/inputtext'
import Button from 'primevue/button'
import ProgressBar from 'primevue/progressbar'
import { getSyncOptions, syncProducts, type SyncResult } from '../api/client'

const emit = defineEmits<{ synced: []; cancel: [] }>()

const filters = ref<Record<string, string>>({
  kategori: '',
  typ: '',
  stil: '',
  forpackning: '',
  'pris-till': '',
  'pris-fran': '',
  land: '',
  q: '',
  butik: '',
})

// Exact values Systembolaget accepts. Anything else (e.g. "Flaska" instead of
// "Glasflaska") matches nothing, so offer a list rather than free text.
const selects = [
  { key: 'kategori', label: 'Category (kategori)', example: 'Öl, Vin, Sprit' },
  { key: 'typ', label: 'Type (typ)', example: 'Ale, Ljus lager' },
  { key: 'stil', label: 'Style (stil)', example: 'Internationell stil' },
  { key: 'forpackning', label: 'Packaging (forpackning)', example: 'Burk, Glasflaska' },
  { key: 'land', label: 'Country (land)', example: 'Sverige' },
]
const options = ref<Record<string, string[]>>({})
const pendingRequests = ref(0)
const optionsError = ref(false) // fall back to free text

// Latest request per field, so a slow stale response can't overwrite a newer one.
let requestCounter = 0
const latestRequest: Record<string, number> = {}

// Loads options narrowed by the chosen category/type, replacing only `keys`.
async function loadOptions(keys: string[]) {
  const request = ++requestCounter
  for (const key of keys) latestRequest[key] = request
  const { kategori, typ } = filters.value
  const narrowBy: Record<string, string> = {}
  if (kategori) narrowBy.kategori = kategori
  if (typ) narrowBy.typ = typ

  pendingRequests.value++
  try {
    const res = await getSyncOptions(narrowBy)
    for (const key of keys) {
      if (latestRequest[key] !== request) continue
      options.value[key] = [...(res[key] ?? [])].sort((a, b) => a.localeCompare(b, 'sv'))
    }
  } catch (e) {
    console.error('Failed to load sync options:', e)
    optionsError.value = true
  } finally {
    pendingRequests.value--
  }
}

// Type and style depend on the category, so they stay empty until one is picked.
function needsCategory(key: string) {
  return (key === 'typ' || key === 'stil') && !filters.value.kategori
}

watch(() => filters.value.kategori, () => {
  if (optionsError.value) return
  filters.value.typ = ''
  filters.value.stil = ''
  options.value.typ = []
  options.value.stil = []
  if (filters.value.kategori) loadOptions(['typ', 'stil'])
})

watch(() => filters.value.typ, () => {
  if (optionsError.value || !filters.value.kategori) return
  filters.value.stil = ''
  loadOptions(['stil'])
})

onMounted(() => loadOptions(['kategori', 'forpackning', 'land']))

const syncing = ref(false)
const result = ref<string | null>(null)
const error = ref<string | null>(null)
const progress = ref(0)
const progressText = ref('')

function resultText(res: SyncResult) {
  const parts = [`Synced ${res.synced} products`]
  if (res.removed) parts.push(`removed ${res.removed} discontinued`)
  if (res.discontinued) parts.push(`kept ${res.discontinued} discontinued that are in lists, games or have comments`)
  if (res.checkSkipped) parts.push(`did not check for discontinued products: ${res.checkSkipped}`)
  return parts.join(', ')
}

async function doSync() {
  syncing.value = true
  result.value = null
  error.value = null
  progress.value = 0
  progressText.value = ''

  const active: Record<string, string> = {}
  for (const [k, v] of Object.entries(filters.value)) {
    if (v) active[k] = v
  }

  try {
    const res = await syncProducts(active, (p) => {
      progress.value = Math.round((p.page / p.totalPages) * 100)
      progressText.value = `Page ${p.page}/${p.totalPages} (${p.products} products)`
    }, (p) => {
      progress.value = Math.round((p.done / p.total) * 100)
      progressText.value = `Checking for discontinued products ${p.done}/${p.total}`
    })
    result.value = resultText(res)
    progress.value = 100
    progressText.value = ''
    setTimeout(() => emit('synced'), 3000)
  } catch (e: any) {
    error.value = e.message || 'Sync failed'
  } finally {
    syncing.value = false
  }
}
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h3>Sync from Systembolaget</h3>
    </div>
    <div class="sync-dialog">
      <div class="sync-grid">
        <div v-for="s in selects" :key="s.key" class="field">
          <label>{{ s.label }}</label>
          <InputText v-if="optionsError" v-model="filters[s.key]" :placeholder="`e.g. ${s.example}`" />
          <Select
            v-else
            v-model="filters[s.key]"
            :options="options[s.key] ?? []"
            :loading="pendingRequests > 0 && !options[s.key]?.length && !needsCategory(s.key)"
            :disabled="needsCategory(s.key)"
            :placeholder="needsCategory(s.key) ? 'Pick a category first' : 'All'"
            filter
            showClear
          />
        </div>
        <div class="price-row">
          <div class="field">
            <label>Min price (pris-fran)</label>
            <InputText v-model="filters['pris-fran']" placeholder="0" />
          </div>
          <div class="field">
            <label>Max price (pris-till)</label>
            <InputText v-model="filters['pris-till']" placeholder="e.g. 15" />
          </div>
        </div>
        <div class="field">
          <label>Text search (q)</label>
          <InputText v-model="filters.q" placeholder="Free text..." />
        </div>
        <div class="field">
          <label>Store ID (butik)</label>
          <InputText v-model="filters.butik" placeholder="e.g. 0176" />
        </div>
      </div>

      <div v-if="syncing" style="margin-top: 0.75rem;">
        <ProgressBar :value="progress" style="height: 1.25rem;" />
        <small v-if="progressText" class="progress-text">{{ progressText }}</small>
      </div>

      <div class="sync-actions">
        <Button label="Start Sync" icon="pi pi-sync" :loading="syncing" @click="doSync" />
        <Button label="Cancel" severity="secondary" @click="$emit('cancel')" :disabled="syncing" />
        <span v-if="result" class="sync-success">{{ result }}</span>
        <span v-if="error" class="sync-error">{{ error }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.sync-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
  gap: 0.75rem;
}

/* Keeps min and max price side by side at every width. */
.price-row {
  grid-column: span 2;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.75rem;
  align-items: end; /* inputs stay level if a label wraps */
}

@media (max-width: 520px) {
  .price-row {
    grid-column: 1 / -1;
  }
}

.sync-actions {
  display: flex;
  gap: 0.75rem;
  margin-top: 0.75rem;
  align-items: center;
}

.sync-success {
  color: var(--success);
  font-weight: 600;
  font-size: 0.875rem;
}

.sync-error {
  color: var(--danger);
  font-size: 0.875rem;
}

.progress-text {
  color: var(--text-muted);
  margin-top: 0.25rem;
  display: block;
  font-size: 0.8rem;
}
</style>
