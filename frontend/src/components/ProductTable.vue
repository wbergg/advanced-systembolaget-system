<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import DataTable from 'primevue/datatable'
import Column from 'primevue/column'
import InputText from 'primevue/inputtext'
import TreeSelect from 'primevue/treeselect'
import MultiSelect from 'primevue/multiselect'
import Select from 'primevue/select'
import ProductDetail from './ProductDetail.vue'
import ReleaseBadge from './ReleaseBadge.vue'
import Button from 'primevue/button'
import { getProducts, getDistinctValues, getOnlineStock, addToSharedList, deleteProduct, type Product, type ListParams, type OnlineStock } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { buildCategoryTree, categoryLabel, deselectPath, pathsToKeys, selectPath } from '../utils/categoryTree'
import { describeStock } from '../utils/onlineStock'

const authStore = useAuthStore()
const props = defineProps<{ activeSharedListId?: number }>()
const emit = defineEmits<{ sharedListChanged: [] }>()

const products = ref<Product[]>([])
const totalRecords = ref(0)
const loading = ref(false)
const expandedRows = ref<Record<string, boolean>>({})

const search = ref('')
const categoryFilter = ref<string[]>([])
const minPrice = ref<number | undefined>()
const maxPrice = ref<number | undefined>()
const sortField = ref('name')
const sortDir = ref('asc')
const page = ref(1)
const pageSize = ref(50)

const nameFilter = ref('')
const producerFilter = ref('')
const countryFilter = ref<string[]>([])
const packagingFilter = ref<string[]>([])
const volumeFilter = ref<string[]>([])
const minAbv = ref<number | undefined>()
const maxAbv = ref<number | undefined>()
const minOnline = ref<number | undefined>()
const maxOnline = ref<number | undefined>()

const releaseFilter = ref<ListParams['release'] | null>(null)
const releaseOptions = [
  { label: 'Available now', value: 'available' },
  { label: 'Upcoming', value: 'upcoming' },
]

const categoryPaths = ref<string[]>([])
const countryOptions = ref<string[]>([])
const packagingOptions = ref<string[]>([])
const volumeOptions = ref<string[]>([])

async function loadFilterOptions() {
  const [categories, countries, pkgs, volumes] = await Promise.all([
    getDistinctValues('category'),
    getDistinctValues('country'),
    getDistinctValues('packaging'),
    getDistinctValues('volume'),
  ])
  categoryPaths.value = categories
  countryOptions.value = countries
  packagingOptions.value = pkgs
  volumeOptions.value = volumes
}

const categoryTree = computed(() => buildCategoryTree(categoryPaths.value))
const categoryKeys = computed(() =>
  categoryFilter.value.length > 0 ? pathsToKeys(categoryTree.value, categoryFilter.value) : null)
const categoryText = computed(() => {
  const n = categoryFilter.value.length
  if (n === 0) return 'All'
  return n > 2 ? `${n} selected` : categoryFilter.value.map(categoryLabel).join(', ')
})

// Show types right away; while searching, open every branch so hits are visible.
const expandedCategories = ref<Record<string, boolean>>({})

function expandCategories(all: boolean) {
  const expanded: Record<string, boolean> = {}
  for (const root of categoryTree.value) {
    expanded[root.key] = true
    if (all) root.children!.forEach(type => { expanded[type.key] = true })
  }
  expandedCategories.value = expanded
}
watch(categoryTree, () => expandCategories(false))

function onCategorySelect(node: { key: string }) {
  categoryFilter.value = selectPath(categoryFilter.value, node.key)
}

function onCategoryUnselect(node: { key: string }) {
  categoryFilter.value = deselectPath(categoryTree.value, categoryFilter.value, node.key)
}

// Expands every product on the current page.
function expandAll() {
  expandedRows.value = Object.fromEntries(products.value.map(p => [p.productId, true]))
}

function collapseAll() {
  expandedRows.value = {}
}

function toQuantity(text: string | undefined): number | undefined {
  return text && /^\d+$/.test(text.trim()) ? Number(text) : undefined
}

// Maps column field names to backend sort keys
const colSortMap: Record<string, string> = {
  productNameBold: 'name',
  producerName: 'producer',
  price: 'price',
  alcoholPercentage: 'alcohol',
  volume: 'volume',
  categoryLevel1: 'category',
  country: 'country',
  onlineStock: 'online',
}

function toggleSort(field: string) {
  const backendField = colSortMap[field] || field
  if (sortField.value === backendField) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortField.value = backendField
    sortDir.value = 'asc'
  }
  page.value = 1
  loadData()
}

function sortIcon(field: string): string {
  const backendField = colSortMap[field] || field
  if (sortField.value !== backendField) return 'pi pi-sort-alt'
  return sortDir.value === 'asc' ? 'pi pi-sort-amount-up-alt' : 'pi pi-sort-amount-down'
}

function isSorted(field: string): boolean {
  return sortField.value === (colSortMap[field] || field)
}

// Online stock changes all the time, so it is looked up live for the products on
// screen. That takes seconds, so the table doesn't wait for it.
const onlineStock = ref<Record<string, OnlineStock>>({})
const loadingStock = ref(false)
let stockRequest = 0

async function loadOnlineStock() {
  const request = ++stockRequest
  const numbers = products.value.map(p => p.productNumber).filter(n => /^\d+$/.test(n))
  onlineStock.value = {}
  loadingStock.value = numbers.length > 0
  if (numbers.length === 0) return
  try {
    const stock = await getOnlineStock(numbers)
    if (request === stockRequest) onlineStock.value = stock
  } catch (e) {
    console.error('Failed to load online stock:', e)
  } finally {
    if (request === stockRequest) loadingStock.value = false
  }
}

async function loadData() {
  loading.value = true
  try {
    const params: ListParams = {
      search: search.value || undefined,
      category: categoryFilter.value,
      minPrice: minPrice.value,
      maxPrice: maxPrice.value,
      minAbv: minAbv.value,
      maxAbv: maxAbv.value,
      minOnline: minOnline.value,
      maxOnline: maxOnline.value,
      sortBy: sortField.value,
      sortDir: sortDir.value,
      page: page.value,
      pageSize: pageSize.value,
      name: nameFilter.value || undefined,
      producer: producerFilter.value || undefined,
      country: countryFilter.value.length > 0 ? countryFilter.value : undefined,
      packaging: packagingFilter.value.length > 0 ? packagingFilter.value : undefined,
      volume: volumeFilter.value.length > 0 ? volumeFilter.value : undefined,
      release: releaseFilter.value ?? undefined,
    }
    const res = await getProducts(params)
    products.value = res.products || []
    totalRecords.value = res.total
    loadOnlineStock()
  } catch (e) {
    console.error('Failed to load products:', e)
  } finally {
    loading.value = false
  }
}

function onPage(event: { page: number; rows: number }) {
  page.value = event.page + 1
  pageSize.value = event.rows
  loadData()
}

let textTimeout: ReturnType<typeof setTimeout>
watch([search, nameFilter, producerFilter, minOnline, maxOnline], () => {
  clearTimeout(textTimeout)
  textTimeout = setTimeout(() => {
    page.value = 1
    loadData()
  }, 300)
})

// List upcoming products in the order they are released. Must come before the
// watcher below, which loads the data.
watch(releaseFilter, (value) => {
  if (value === 'upcoming') {
    sortField.value = 'launch'
    sortDir.value = 'asc'
  } else if (sortField.value === 'launch') {
    sortField.value = 'name'
    sortDir.value = 'asc'
  }
})

watch([categoryFilter, minPrice, maxPrice, minAbv, maxAbv, countryFilter, packagingFilter, volumeFilter, releaseFilter], () => {
  page.value = 1
  loadData()
})

const errorMsg = ref('')
let errorTimeout: ReturnType<typeof setTimeout>

function showError(msg: string) {
  errorMsg.value = msg
  clearTimeout(errorTimeout)
  errorTimeout = setTimeout(() => { errorMsg.value = '' }, 4000)
}

async function doAddToSharedList(productId: string) {
  try {
    if (!props.activeSharedListId) {
      showError('Select a shared list first (open Lists panel).')
      return
    }
    await addToSharedList(props.activeSharedListId, productId)
    emit('sharedListChanged')
  } catch (e: any) {
    showError(e?.message || String(e))
  }
}

async function doDeleteProduct(productId: string) {
  if (!confirm('Delete this product from the database?')) return
  try {
    await deleteProduct(productId)
    loadData()
  } catch (e: any) {
    showError(e?.message || String(e))
  }
}

function resetFilters() {
  search.value = ''
  categoryFilter.value = []
  minPrice.value = undefined
  maxPrice.value = undefined
  minAbv.value = undefined
  maxAbv.value = undefined
  minOnline.value = undefined
  maxOnline.value = undefined
  nameFilter.value = ''
  producerFilter.value = ''
  countryFilter.value = []
  packagingFilter.value = []
  volumeFilter.value = []
  releaseFilter.value = null
  sortField.value = 'name'
  sortDir.value = 'asc'
  page.value = 1
  loadData()
}

function reload() {
  loadData()
  loadFilterOptions()
}

defineExpose({ reload })

onMounted(() => {
  loadData()
  loadFilterOptions()
})
</script>

<template>
  <div class="card">
    <div class="filters">
      <div class="filter-group">
        <label>Search:</label>
        <InputText v-model="search" placeholder="Name, producer, taste, id, nr..." />
      </div>
      <div class="filter-group">
        <label>Name:</label>
        <InputText v-model="nameFilter" placeholder="Filter name..." />
      </div>
      <div class="filter-group">
        <label>Producer:</label>
        <InputText v-model="producerFilter" placeholder="Filter producer..." />
      </div>
      <div class="filter-group">
        <label>Category:</label>
        <TreeSelect
          :modelValue="categoryKeys"
          @update:modelValue="keys => { if (!keys) categoryFilter = [] }"
          @node-select="onCategorySelect"
          @node-unselect="onCategoryUnselect"
          :options="categoryTree"
          selectionMode="checkbox"
          filter
          filterPlaceholder="e.g. Ale"
          v-model:expandedKeys="expandedCategories"
          @filter="e => expandCategories(!!e.value.trim())"
          @hide="expandCategories(false)"
          placeholder="All"
          showClear
          emptyMessage="No categories, sync some products first"
        >
          <template #value><span :title="categoryText">{{ categoryText }}</span></template>
        </TreeSelect>
      </div>
      <div class="filter-group">
        <label>Country:</label>
        <MultiSelect v-model="countryFilter" :options="countryOptions.map(v => ({ label: v, value: v }))" optionLabel="label" optionValue="value" placeholder="All" :maxSelectedLabels="2" />
      </div>
      <div class="filter-group">
        <label>Volume:</label>
        <MultiSelect v-model="volumeFilter" :options="volumeOptions.map(v => ({ label: v, value: v }))" optionLabel="label" optionValue="value" placeholder="All" :maxSelectedLabels="2" />
      </div>
      <div class="filter-group">
        <label>Packaging:</label>
        <MultiSelect v-model="packagingFilter" :options="packagingOptions.map(v => ({ label: v, value: v }))" optionLabel="label" optionValue="value" placeholder="All" :maxSelectedLabels="2" />
      </div>
      <div class="filter-group">
        <label>Release:</label>
        <Select v-model="releaseFilter" :options="releaseOptions" optionLabel="label" optionValue="value" placeholder="All" showClear />
      </div>
      <div class="filter-group">
        <label>Min price:</label>
        <InputText :modelValue="minPrice != null ? String(minPrice) : ''" @update:modelValue="v => minPrice = v ? Number(v) : undefined" placeholder="0" />
      </div>
      <div class="filter-group">
        <label>Max price:</label>
        <InputText :modelValue="maxPrice != null ? String(maxPrice) : ''" @update:modelValue="v => maxPrice = v ? Number(v) : undefined" placeholder="∞" />
      </div>
      <div class="filter-group">
        <label>Min ABV%:</label>
        <InputText :modelValue="minAbv != null ? String(minAbv) : ''" @update:modelValue="v => minAbv = v ? Number(v) : undefined" placeholder="0" />
      </div>
      <div class="filter-group">
        <label>Max ABV%:</label>
        <InputText :modelValue="maxAbv != null ? String(maxAbv) : ''" @update:modelValue="v => maxAbv = v ? Number(v) : undefined" placeholder="∞" />
      </div>
      <div class="filter-group" title="Quantity as of the last sync, or the last time the product was shown">
        <label>Min online:</label>
        <InputText :modelValue="minOnline != null ? String(minOnline) : ''" @update:modelValue="v => minOnline = toQuantity(v)" placeholder="0" />
      </div>
      <div class="filter-group" title="Quantity as of the last sync, or the last time the product was shown">
        <label>Max online:</label>
        <InputText :modelValue="maxOnline != null ? String(maxOnline) : ''" @update:modelValue="v => maxOnline = toQuantity(v)" placeholder="∞" />
      </div>
      <div class="filter-actions">
        <Button label="Reset Filters" severity="danger" size="small" @click="resetFilters" />
      </div>
    </div>

    <div v-if="errorMsg" class="error-banner">
      <i class="pi pi-lock" style="font-size: 0.85rem"></i>
      {{ errorMsg }}
      <i class="pi pi-times" style="cursor: pointer; margin-left: auto; font-size: 0.75rem;" @click="errorMsg = ''"></i>
    </div>

    <div class="table-toolbar">
      <div class="results-count">{{ totalRecords }} product{{ totalRecords === 1 ? '' : 's' }}</div>
      <div class="expand-buttons">
        <Button label="Expand all" icon="pi pi-angle-double-down" size="small" severity="secondary" text title="Expand all products on this page" :disabled="products.length === 0" @click="expandAll" />
        <Button label="Collapse all" icon="pi pi-angle-double-up" size="small" severity="secondary" text :disabled="Object.keys(expandedRows).length === 0" @click="collapseAll" />
      </div>
    </div>

    <DataTable
      :value="products"
      :loading="loading"
      :lazy="true"
      :paginator="true"
      :rows="pageSize"
      :totalRecords="totalRecords"
      :rowsPerPageOptions="[25, 50, 100]"
      @page="onPage"
      v-model:expandedRows="expandedRows"
      dataKey="productId"
      stripedRows
      size="small"
    >
      <Column expander style="width: 3rem" />
      <Column header="" style="width: 50px">
        <template #body="{ data }">
          <img v-if="data.imageUrl" :src="data.imageUrl.replace('_400.', '_60.')" style="height: 40px; border-radius: 3px;" />
        </template>
      </Column>
      <Column field="productNameBold">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('productNameBold') }" @click="toggleSort('productNameBold')">
            Name <i :class="sortIcon('productNameBold')"></i>
          </span>
        </template>
        <template #body="{ data }">
          {{ data.productNameBold }}
          <span v-if="data.productNameThin" style="color: var(--text-muted)"> {{ data.productNameThin }}</span>
          <ReleaseBadge :date="data.productLaunchDate" style="margin-left: 0.5rem" />
          <span v-if="data.isNews" class="badge-news" style="margin-left: 0.5rem">NY</span>
          <span v-if="data.isOrganic" class="badge-organic" style="margin-left: 0.5rem">EKO</span>
          <i v-if="data.note" class="pi pi-comment" style="margin-left: 0.5rem; color: var(--text-faint); font-size: 0.8rem" title="Has note"></i>
        </template>
      </Column>
      <Column field="producerName">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('producerName') }" @click="toggleSort('producerName')">
            Producer <i :class="sortIcon('producerName')"></i>
          </span>
        </template>
      </Column>
      <Column field="price" style="width: 90px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('price') }" @click="toggleSort('price')">
            Price <i :class="sortIcon('price')"></i>
          </span>
        </template>
        <template #body="{ data }">{{ data.price }} kr</template>
      </Column>
      <Column field="alcoholPercentage" style="width: 80px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('alcoholPercentage') }" @click="toggleSort('alcoholPercentage')">
            ABV% <i :class="sortIcon('alcoholPercentage')"></i>
          </span>
        </template>
        <template #body="{ data }">{{ data.alcoholPercentage }}%</template>
      </Column>
      <Column field="volume" style="width: 130px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('volume') }" @click="toggleSort('volume')">
            Volume <i :class="sortIcon('volume')"></i>
          </span>
        </template>
        <template #body="{ data }">{{ data.volumeText }}</template>
      </Column>
      <Column field="categoryLevel1" style="width: 190px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('categoryLevel1') }" @click="toggleSort('categoryLevel1')">
            Category <i :class="sortIcon('categoryLevel1')"></i>
          </span>
        </template>
        <template #body="{ data }">
          {{ data.categoryLevel1 }}
          <div v-if="data.categoryLevel2" class="subcategory">
            {{ [data.categoryLevel2, data.categoryLevel3].filter(Boolean).join(' / ') }}
          </div>
        </template>
      </Column>
      <Column field="country" style="width: 140px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('country') }" @click="toggleSort('country')">
            Country <i :class="sortIcon('country')"></i>
          </span>
        </template>
      </Column>
      <Column field="packagingLevel1" style="width: 120px" header="Pkg" />
      <Column field="onlineStock" style="width: 100px">
        <template #header>
          <span class="sort-header" :class="{ active: isSorted('onlineStock') }" @click="toggleSort('onlineStock')">
            Online <i :class="sortIcon('onlineStock')"></i>
          </span>
        </template>
        <template #body="{ data }">
          <i v-if="loadingStock" class="pi pi-spin pi-spinner stock-none"></i>
          <span v-else :class="describeStock(onlineStock[data.productId]).orderable ? 'stock-ok' : 'stock-none'" :title="describeStock(onlineStock[data.productId]).long">
            {{ describeStock(onlineStock[data.productId]).short }}
          </span>
        </template>
      </Column>
      <Column header="" :style="{ width: authStore.isAdmin ? '120px' : '90px' }">
        <template #body="{ data }">
          <div style="display: flex; gap: 0.25rem;">
            <Button icon="pi pi-list" severity="info" rounded size="small"
              title="Add to shared list"
              @click="doAddToSharedList(data.productId)" />
            <Button v-if="authStore.isAdmin" icon="pi pi-trash" severity="danger" rounded size="small"
              title="Delete product"
              @click="doDeleteProduct(data.productId)" />
          </div>
        </template>
      </Column>

      <template #expansion="{ data }">
        <div style="max-width: 700px;">
          <ProductDetail :product="data" :onlineStock="loadingStock ? 'Checking...' : describeStock(onlineStock[data.productId]).long" @updated="loadData" />
        </div>
      </template>

      <template #empty>
        <div style="text-align: center; padding: 2rem; color: var(--text-muted)">
          No products found. Try syncing some data first.
        </div>
      </template>
    </DataTable>
  </div>
</template>

<style scoped>
.table-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
}

.stock-ok {
  color: var(--success);
  font-weight: 600;
}

.stock-none {
  color: var(--text-muted);
}

.expand-buttons {
  display: flex;
  gap: 0.25rem;
}

.sort-header {
  cursor: pointer;
  user-select: none;
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  color: var(--text-secondary);
  transition: color 0.15s;
}

.sort-header i {
  font-size: 0.7rem;
  color: var(--text-faint);
  transition: color 0.15s;
}

.sort-header:hover {
  color: var(--text);
}

.sort-header:hover i {
  color: var(--text-muted);
}

.sort-header.active {
  color: var(--accent);
}

.sort-header.active i {
  color: var(--accent);
}

.subcategory {
  font-size: 0.75rem;
  color: var(--text-muted);
}

.results-count {
  font-size: 0.8rem;
  color: var(--text-muted);
  margin-bottom: 0.4rem;
}

.error-banner {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  background: var(--warning-light);
  color: #92400e;
  border: 1px solid #f0c36d;
  border-radius: 6px;
  padding: 0.6rem 1rem;
  margin-bottom: 0.75rem;
  font-size: 0.85rem;
  font-weight: 500;
}
</style>
