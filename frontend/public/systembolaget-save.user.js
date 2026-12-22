// ==UserScript==
// @name         Advanced Systembolaget System – Spara listan
// @namespace    https://github.com/wbergg/advanced-systembolaget-system
// @version      1.0.0
// @description  Saves a shared list to your own lists on systembolaget.se
// @match        https://www.systembolaget.se/*
// @match        *://*/delad-lista/*
// @run-at       document-start
// @grant        none
// @noframes
// ==/UserScript==

// The shared list page opens systembolaget.se/#ass-list=<json>. This script
// picks the list up there, where the visitor's login is available, and saves
// it after they confirm. The login token is only ever sent to Systembolaget's
// own API. Mirrors what their "Spara listan" button does, plus quantities.
(function () {
  'use strict'

  const SITE = 'https://www.systembolaget.se'
  const API = 'https://api-extern.systembolaget.se/sb-api-ecommerce/v2'
  const HASH = '#ass-list='
  const STORE = 'ass-pending-list'
  const MAX_AGE = 30 * 60 * 1000

  if (location.origin !== SITE) {
    // Tells SharedListView.vue that the script is installed. <html> may not
    // have been parsed yet at document-start.
    const mark = () => { document.documentElement.dataset.assSaver = '1' }
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', mark, { once: true })
    else mark()
    return
  }

  // ── Pending list ──
  // Kept in sessionStorage so it survives a detour through the login pages.

  // Any site can link here, so nothing in the hash is trusted.
  function parseList(raw) {
    const data = JSON.parse(decodeURIComponent(raw))
    const quantities = new Map()
    for (const [id, qty] of data.items) {
      if (!/^\d{1,12}$/.test(id)) throw new Error('bad product id')
      quantities.set(id, Math.min(Math.max(Math.trunc(Number(qty)) || 1, 1), 999))
    }
    if (!quantities.size) throw new Error('empty list')
    const name = String(data.name || '').trim().slice(0, 100) || 'Delad lista'
    return { name, items: [...quantities], savedAt: Date.now() }
  }

  function loadPending() {
    try {
      const list = JSON.parse(sessionStorage.getItem(STORE))
      if (list && Date.now() - list.savedAt < MAX_AGE) return list
    } catch { /* treated as nothing pending */ }
    sessionStorage.removeItem(STORE)
    return null
  }

  if (location.hash.startsWith(HASH)) {
    try {
      sessionStorage.setItem(STORE, JSON.stringify(parseList(location.hash.slice(HASH.length))))
    } catch (e) {
      console.error('[spara listan] ignoring malformed list', e)
    }
    history.replaceState(history.state, '', location.pathname + location.search)
  }

  if (!loadPending()) return

  // ── Systembolaget API ──

  async function getSession() {
    const res = await fetch('/api/auth/session/', { credentials: 'same-origin' })
    if (!res.ok) throw new Error(`Could not check your login (${res.status})`)
    const session = await res.json()
    return session?.access_token ? session : null
  }

  // The public key their own frontend uses, inlined in one of its bundles.
  async function getApiKey() {
    for (const script of document.querySelectorAll('script[src*="/_next/"]')) {
      const res = await fetch(script.src).catch(() => null)
      const key = res?.ok && (await res.text()).match(/NEXT_PUBLIC_API_KEY_APIM:"([^"]+)"/)
      if (key) return key[1]
    }
    throw new Error('Could not find Systembolaget\'s API key. Their site may have changed.')
  }

  function apiClient(key, token) {
    return async (method, path, body) => {
      const res = await fetch(API + path, {
        method,
        headers: {
          'Content-Type': 'application/json',
          'Ocp-Apim-Subscription-Key': key,
          Authorization: `Bearer ${token}`,
        },
        body: body && JSON.stringify(body),
      })
      const text = await res.text()
      if (!res.ok) {
        console.error('[spara listan]', method, path, res.status, text)
        throw new Error(`Systembolaget answered with an error (${res.status})`)
      }
      return text ? JSON.parse(text) : null
    }
  }

  const productName = p => [p.productNameBold, p.productNameThin].filter(Boolean).join(' ')

  // Their site never sets quantities, so this is a best effort: send them the
  // way their edit form sends items back, then check what was actually stored.
  // Falls back to writing them in the description.
  async function saveQuantities(api, listId, list) {
    const wanted = new Map(list.items)
    const read = () => api('GET', `/beveragelistitem/list/${listId}/`)
    const hasAll = items => items.every(p => (p.quantity ?? 1) === (wanted.get(p.productId) ?? 1))

    const before = (await read()).beverageListItems
    if (hasAll(before)) return 'stored'

    try {
      await api('PUT', '/beveragelist/', {
        commands: [{
          listId,
          name: list.name,
          description: '',
          beverageListItems: before.map(p => ({ ...p, quantity: wanted.get(p.productId) ?? 1 })),
        }],
      })
    } catch (e) {
      console.warn('[spara listan] quantities were refused', e)
    }

    const after = (await read()).beverageListItems
    const kept = new Set(after.map(p => p.productId))
    const lost = before.map(p => p.productId).filter(id => !kept.has(id))
    if (lost.length) await api('POST', '/beveragelistitem/', { listId, productIds: lost })
    else if (hasAll(after)) return 'stored'

    const description = before
      .filter(p => wanted.get(p.productId) > 1)
      .map(p => `${wanted.get(p.productId)}× ${productName(p)}`)
      .join(', ')
    await api('PUT', '/beveragelist/', { commands: [{ listId, name: list.name, description }] })
    return (await read()).description === description ? 'description' : 'failed'
  }

  async function save(list, session) {
    const api = apiClient(await getApiKey(), session.access_token)
    const created = await api('POST', '/beveragelist/', {
      name: list.name,
      description: '',
      productIds: list.items.map(([id]) => id),
    })
    const problem = created?.validationInformationList?.[0]?.type
    if (problem === 'ExceededMaxNumberOfBeverageLists') throw new Error('You already have the maximum number of lists on Systembolaget.')
    if (problem === 'ExceededMaxNumberOfBeverageListItems') throw new Error('The list has more products than Systembolaget allows.')
    if (problem) throw new Error(`Systembolaget refused the list (${problem})`)

    // It exists from here on, so a reload must not offer to create it again.
    sessionStorage.removeItem(STORE)

    const listId = created?.beverageListId
    if (!listId) {
      console.warn('[spara listan] no list id in response', created)
      return { url: '/mina-sidor/mina-listor/', quantities: 'failed', saved: null }
    }
    const result = { url: `/mina-sidor/mina-listor/${listId}/`, quantities: 'failed', saved: null }
    try {
      result.quantities = await saveQuantities(api, listId, list)
      result.saved = (await api('GET', `/beveragelistitem/list/${listId}/`)).beverageListItems.length
    } catch (e) {
      console.error('[spara listan] list saved, but not its quantities', e)
    }
    return result
  }

  // ── Dialog ──

  const CSS = `
    dialog { border: 0; border-radius: 12px; padding: 24px; width: min(420px, calc(100vw - 32px)); box-sizing: border-box;
      font: 16px/1.5 system-ui, sans-serif; color: #2d2926; background: #fff; box-shadow: 0 12px 48px rgba(0,0,0,.3); }
    dialog::backdrop { background: rgba(0,0,0,.5); }
    h2 { font-size: 20px; line-height: 1.3; margin: 0 0 8px; overflow-wrap: anywhere; }
    p { margin: 0 0 20px; white-space: pre-line; }
    div { display: flex; gap: 8px; justify-content: flex-end; }
    button { font: inherit; font-weight: 600; padding: 10px 20px; border-radius: 999px; border: 1px solid #2d6a4f; cursor: pointer; background: #fff; color: #2d6a4f; }
    button.primary { background: #2d6a4f; color: #fff; }
    button:focus-visible { outline: 2px solid #2d2926; outline-offset: 2px; }
  `

  let dialog

  function el(tag, props) {
    return Object.assign(document.createElement(tag), props)
  }

  function show(title, text, buttons = []) {
    if (!dialog) {
      const host = el('div')
      const root = host.attachShadow({ mode: 'closed' })
      dialog = el('dialog')
      root.append(el('style', { textContent: CSS }), dialog)
      document.documentElement.append(host)
    }
    const row = el('div')
    row.append(...buttons.map(([label, onclick], i) =>
      el('button', { textContent: label, onclick, className: i === buttons.length - 1 ? 'primary' : '' })))
    dialog.replaceChildren(el('h2', { textContent: title }), el('p', { textContent: text }), row)
    // Escape means "not now" while there is a choice, and nothing mid-save.
    dialog.oncancel = e => { if (buttons.length) cancel(); else e.preventDefault() }
    if (!dialog.open) dialog.showModal()
  }

  function cancel() {
    sessionStorage.removeItem(STORE)
    dialog.close()
  }

  const products = n => `${n} ${n === 1 ? 'product' : 'products'}`

  async function confirmSave() {
    const list = loadPending()
    if (!list) return
    try {
      const session = await getSession()
      if (!session) {
        show('Log in to save the list', `"${list.name}" will be saved once you have logged in to Systembolaget.`, [
          ['Cancel', cancel],
          ['Log in', () => { location.href = '/konto/logga-in/?callbackUrl=%2F' }],
        ])
        return
      }
      show(`Save "${list.name}"?`, `${products(list.items.length)} will be saved as a new list in your Systembolaget account.`, [
        ['Cancel', cancel],
        ['Save', () => runSave(list, session)],
      ])
    } catch (e) {
      showError(e)
    }
  }

  async function runSave(list, session) {
    show('Saving…', `Saving "${list.name}" to your lists.`)
    try {
      const { url, quantities, saved } = await save(list, session)
      const notes = []
      if (saved !== null && saved < list.items.length) {
        notes.push(`Systembolaget only accepted ${saved} of ${products(list.items.length)}.`)
      }
      if (list.items.some(([, qty]) => qty > 1)) {
        if (quantities === 'description') notes.push('Quantities are in the list description.')
        if (quantities === 'failed') notes.push('The quantities could not be saved.')
      }
      show('List saved', notes.join('\n') || `"${list.name}" is now in your lists.`, [
        ['Close', () => dialog.close()],
        ['Open list', () => { location.href = url }],
      ])
    } catch (e) {
      showError(e)
    }
  }

  function showError(e) {
    console.error('[spara listan]', e)
    show('Could not save the list', e.message, [['Cancel', cancel], ['Try again', confirmSave]])
  }

  // Stay out of the way of the login pages; their site may leave them without
  // a full page load, hence the polling.
  function start() {
    if (!location.pathname.startsWith('/konto/')) return confirmSave()
    const timer = setInterval(() => {
      if (location.pathname.startsWith('/konto/')) return
      clearInterval(timer)
      confirmSave()
    }, 1000)
  }

  if (document.readyState === 'complete') start()
  else addEventListener('load', start, { once: true })
})()
