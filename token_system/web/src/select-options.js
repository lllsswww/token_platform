export function tenantOptions(tenants, { showStatus = false } = {}) {
  return (tenants || []).map((t) => ({
    value: t.id,
    label: showStatus ? `${t.name} (${t.status})` : t.name,
    hint: !showStatus && t.status && t.status !== 'active' ? t.status : '',
    search: `${t.id} ${t.name} ${t.status || ''} ${t.settlement_currency || ''}`,
  }))
}

export function tokenOptions(tokens) {
  return (tokens || []).map((t) => ({
    value: t.id,
    label: `${t.name} · sk-${t.token_prefix}…`,
    search: `${t.id} ${t.name} ${t.token_prefix || ''} ${t.tenant_id || ''}`,
  }))
}

export function channelOptions(channels) {
  return (channels || []).map((ch) => ({
    value: ch.id,
    label: ch.name,
    hint: ch.status && ch.status !== 'enabled' && ch.status !== 'active' ? ch.status : '',
    search: `${ch.id} ${ch.name} ${ch.status || ''} ${ch.channel_type || ''}`,
  }))
}

export function namedOptions(items, mapLabel) {
  return (items || []).map((it) => ({
    value: it.id,
    label: mapLabel ? mapLabel(it) : it.name,
    hint: it.status && it.status !== 'enabled' && it.status !== 'active' && it.status !== 'ready' ? it.status : '',
    search: `${it.id} ${it.name || ''} ${it.status || ''}`,
    disabled: !!it.disabled,
  }))
}

export function stringOptions(values, mapHint) {
  return (values || []).map((v) => ({
    value: v,
    label: String(v),
    hint: mapHint ? mapHint(v) : '',
    search: String(v),
  }))
}
