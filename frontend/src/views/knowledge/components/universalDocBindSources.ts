export interface BindableKB {
  id: string
  name: string
  /** Organization name shown as a suffix for KBs shared into an editable space. */
  orgName?: string
}

export interface OwnKBSource {
  id: string
  name: string
  is_temporary?: boolean
}

export interface SharedKBSource {
  knowledge_base?: { id: string; name: string }
  org_name?: string
  permission?: string
}

// Bindable targets are the caller's own non-temporary KBs plus KBs shared to
// an organization where the caller is editor or admin. A viewer share cannot
// publish universal docs to that KB's audience, so it is excluded.
export function mergeBindableKbs(own: OwnKBSource[], shared: SharedKBSource[]): BindableKB[] {
  const seen = new Set<string>()
  const out: BindableKB[] = []
  for (const kb of own) {
    if (!kb || !kb.id || kb.is_temporary || seen.has(kb.id)) continue
    seen.add(kb.id)
    out.push({ id: kb.id, name: kb.name })
  }
  for (const item of shared) {
    const kb = item?.knowledge_base
    if (!kb?.id || seen.has(kb.id)) continue
    if (item.permission !== 'editor' && item.permission !== 'admin') continue
    seen.add(kb.id)
    out.push({ id: kb.id, name: kb.name, orgName: item.org_name })
  }
  return out
}
