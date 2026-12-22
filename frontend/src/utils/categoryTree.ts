import type { TreeNode } from 'primevue/treenode'

// Category paths come from the backend as "level1>level2>level3" (see
// CategoryPathSep in internal/db/products.go). Levels may be empty.
const SEP = '>'

export type CheckboxKeys = Record<string, { checked: boolean; partialChecked: boolean }>

export function buildCategoryTree(paths: string[]): TreeNode[] {
  const roots: TreeNode[] = []
  const byKey = new Map<string, TreeNode>()

  for (const path of paths) {
    let siblings = roots
    const levels = path.split(SEP)
    levels.forEach((label, i) => {
      if (!label) return
      const key = levels.slice(0, i + 1).join(SEP)
      let node = byKey.get(key)
      if (!node) {
        node = { key, label, children: [] }
        byKey.set(key, node)
        siblings.push(node)
      }
      siblings = node.children!
    })
  }

  const sort = (nodes: TreeNode[]) => {
    nodes.sort((a, b) => a.label!.localeCompare(b.label!, 'sv'))
    nodes.forEach(n => sort(n.children!))
  }
  sort(roots)
  return roots
}

/** Checkbox state for TreeSelect, given the selected category paths. */
export function pathsToKeys(tree: TreeNode[], paths: string[]): CheckboxKeys {
  const selected = new Set(paths)
  const keys: CheckboxKeys = {}

  // Returns whether the node or anything below it is checked.
  const visit = (node: TreeNode, parentChecked: boolean): boolean => {
    const checked = parentChecked || selected.has(node.key)
    let below = false
    for (const child of node.children!) below = visit(child, checked) || below
    if (checked || below) keys[node.key] = { checked, partialChecked: !checked }
    return checked || below
  }
  tree.forEach(n => visit(n, false))
  return keys
}

// Ticks are applied to the path list one at a time instead of being read back
// from the tree's checkbox state. PrimeVue marks a parent as checked once all of
// its visible children are, which is wrong when a search hides the others or
// when some products have no subcategory: ticking one style would select them all.

export function selectPath(paths: string[], path: string): string[] {
  return [...paths.filter(p => !isBelow(p, path)), path]
}

/** Unticking something under a selected parent keeps the parent's other children. */
export function deselectPath(tree: TreeNode[], paths: string[], path: string): string[] {
  const withoutPath = (nodes: TreeNode[]): string[] => nodes.flatMap(n => {
    if (n.key === path) return []
    return isBelow(path, n.key) ? withoutPath(n.children!) : [n.key]
  })
  const find = (nodes: TreeNode[], key: string): TreeNode | undefined => {
    const node = nodes.find(n => n.key === key || isBelow(key, n.key))
    return !node || node.key === key ? node : find(node.children!, key)
  }
  return paths.flatMap(p => {
    if (p === path) return []
    return isBelow(path, p) ? withoutPath(find(tree, p)?.children ?? []) : [p]
  })
}

function isBelow(path: string, ancestor: string): boolean {
  return path.startsWith(ancestor + SEP)
}

/** "Öl>Ljus lager>" → "Öl / Ljus lager" */
export function categoryLabel(path: string): string {
  return path.split(SEP).filter(Boolean).join(' / ')
}
