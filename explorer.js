const el = id => document.getElementById(id)
const owner = !!el('root')
const drivePicker = el('drive')
const invitation = owner ? location.hash.slice(1) : new URLSearchParams(location.search).get('share')
if (owner && invitation) history.replaceState(null, '', '/')
let explorerOpen = false
const show = (id, visible) => { el(id).hidden = !visible }
const text = (id, value) => { el(id).textContent = value }
const fail = error => text('error', error.message)
const make = (tag, label = '', style = '') => {
  const node = document.createElement(tag)
  node.className = style
  node.textContent = label
  return node
}
function button(label, action, style) {
  const node = make('button', label, style)
  node.type = 'button'
  node.onclick = () => Promise.resolve(action()).catch(fail)
  return node
}
function link(label, href) {
  const node = make('a', label)
  node.href = href
  return node
}
async function request(url, body, signal) {
  const response = await fetch(url, body ? {method: 'POST', body: new URLSearchParams(body), signal} : {})
  if (!response.ok) throw Error(await response.text())
  return response
}
let state = {}, items = [], dir = '', revision = 0, selected = new Set()
const url = (path, params = {}) => path + '?' + new URLSearchParams({share: state.Share, ...params})
const grants = access => ['View', ...Object.keys(access).filter(key => access[key])].join(' · ')
const expiry = share => share.NoExpiry ? 'No expiry' : 'Expires ' + new Date(share.Expires).toLocaleString()
const theme = dark => {
  document.documentElement.classList.toggle('dark', dark)
  el('theme').ariaLabel = dark ? 'Switch to light mode' : 'Switch to dark mode'
  text('theme', dark ? '☀' : '☾')
}
theme(localStorage.theme === 'dark')
el('theme').onclick = () => {
  const dark = !document.documentElement.classList.contains('dark')
  localStorage.theme = dark ? 'dark' : 'light'
  theme(dark)
}
document.querySelectorAll('[data-close]').forEach(node => {
  node.onclick = () => node.closest('dialog').close()
})
function formatSize(bytes) {
  let unit = 0
  while (bytes >= 1024 && unit < 4) { bytes /= 1024; unit++ }
  return Number(bytes.toFixed(1)) + ' ' + ['B','KB','MB','GB','TB'][unit]
}
function selectionActions() {
  const folders = items.filter(item => item.Folder && selected.has(item.ID))
  if (owner) el('selected').disabled = !selected.size || (folders.length > 0 && selected.size !== 1)
  show('downloadSelected', folders.length >= 2 && state.Access.Download)
  const params = new URLSearchParams({share: state.Share})
  for (const item of folders) params.append('dir', item.ID)
  el('downloadSelected').href = '/zip?' + params
  text('downloadSelected', 'Download selected (' + folders.length + ')')
}
function render() {
  const list = el('list')
  const term = el('search').value.toLowerCase()
  list.replaceChildren()
  for (const item of items) {
    if (!item.Name.toLowerCase().includes(term)) continue
    const {ID: id, Folder: folder, Name: name} = item
    const row = make('div', '', 'row')
    const title = make('div', '', 'name')
    if (folder ? state.Access.Download : owner) {
      const checkbox = make('input')
      checkbox.type = 'checkbox'
      checkbox.ariaLabel = 'Select ' + name
      checkbox.checked = selected.has(id)
      checkbox.onchange = () => {
        if (checkbox.checked) selected.add(id)
        else selected.delete(id)
        selectionActions()
      }
      title.append(checkbox)
    }
    title.append(make('span', '', folder ? 'icon folder' : 'icon'),
      button(name, () => folder ? navigate([...trail, item]) : preview(item), 'filename'))
    const actions = make('div', '', 'actions')
    if (owner) actions.append(button('Share', () => shareDialog([id])))
    if (folder) {
      if (state.Access.Download) actions.append(link('Download ZIP', url('/zip', {dir:id})))
    } else {
      if (state.Access.Download) actions.append(link('Download', url('/download', {id})))
    }
    if (state.Access.Delete) actions.append(button('Delete', () => prepare(id), 'danger'))
    row.append(title, make('span',item.Type,'meta'), make('span',folder ? '—' : formatSize(item.Size),'meta'),
      make('span',new Date(item.Modified).toLocaleString(),'meta'), actions)
    list.append(row)
  }
  selectionActions()
  text('empty', list.childElementCount ? '' : term ? 'No matching files.' : 'No files here.')
}
el('search').oninput = render
async function refresh() {
  if (owner && !explorerOpen) return
  const ticket = ++revision
  text('empty', 'Loading…')
  let response
  try {
    response = await request(url('/files', dir ? {dir} : {}))
  } catch (error) {
    if (ticket === revision) text('empty', 'Unable to load files.')
    throw error
  }
  const next = await response.json()
  if (ticket !== revision) return
  items = next
  selected = new Set(items.filter(item => selected.has(item.ID)).map(item => item.ID))
  render()
}
el('refresh').onclick = () => refresh().catch(fail)
let trail = []
function navigate(next, push = true) {
  if (push) history.pushState({trail:next, root:state.Share, depth:(history.state?.depth || 0)+1}, '')
  trail = next
  dir = trail.at(-1)?.ID || ''
  selected.clear()
  el('search').value = ''
  el('list').replaceChildren()
  el('up').disabled = !dir
  el('back').disabled = !history.state?.depth
  const crumbs = el('crumbs')
  crumbs.replaceChildren(button(state.Folder, () => navigate([])))
  trail.forEach((item, i) => crumbs.append('›', button(item.Name, () => navigate(trail.slice(0,i+1)))))
  return refresh()
}
function shareDialog(ids) {
  const form = el('create')
  form.reset()
  form.elements.minutes.disabled = false
  show('expiryNote', false)
  const choices = el('selection')
  choices.replaceChildren()
  const directory = items.find(item => item.Folder && ids.includes(item.ID))
  show('directoryNote', !!directory)
  text('shareTitle', directory ? 'Share directory' : 'Share files')
  for (const item of directory ? [directory] : items.filter(item => !item.Folder)) {
    const label = make('label')
    const input = make('input')
    input.type = 'checkbox'
    input.name = directory ? 'directory' : 'file'
    input.value = item.ID
    input.checked = ids.includes(item.ID)
    label.append(input, make('span', item.Name))
    choices.append(label)
  }
  choices.onchange = () => { el('link').disabled = !choices.querySelector(':checked') }
  choices.onchange()
  el('shareDialog').showModal()
}
function renderShares() {
  const cards = el('cards')
  cards.replaceChildren()
  for (const share of state.Shares || []) {
    const card = make('article')
    const status = share.Pending ? 'Awaiting approval' : share.Approved ? 'Approved' : share.Link ? '' : 'Invitation expired'
    const field = (label, value, ...controls) => {
      const row = make('div', '', 'share-field')
      row.append(make('strong', label), value)
      if (controls.length) {
        const actions = make('div', '', 'bar')
        actions.append(...controls)
        row.append(actions)
      }
      card.append(row)
    }
    if (status) card.append(make('strong', status))
    field('Files', make('p', share.Files?.join('\n') || 'No files remaining.'))
    field('Permissions', make('p', grants(share.Grants)))
    field('Expiry', make('p', expiry(share)))
    const manage = async (path, params = {}) => {
      await request(path, {share:share.ID, ...params})
      await update()
      if (path === '/publish' && explorerOpen) await refresh()
    }
    if (share.Link) {
      field('Guest link', make('p', share.Link),
        button('Copy link', async () => {
          await navigator.clipboard.writeText(share.Link)
          text('status','Link copied.')
        }), button('QR code', () => {
          el('qr').src = '/qr?' + new URLSearchParams({share:share.ID})
          el('qrDialog').showModal()
        }))
      if (share.Code) {
        field('Guest code', make('code', share.Code), button('Copy code', async () => {
          await navigator.clipboard.writeText(share.Code)
          text('status','Code copied.')
        }))
      } else card.append(make('span', 'Guest code expired'))
      if (share.RemoteLink) {
        field('Remote guest link', make('p', share.RemoteLink),
          button('Copy remote link', () => navigator.clipboard.writeText(share.RemoteLink)),
          button('Remote QR code', () => {
            el('qr').src = '/qr?' + new URLSearchParams({share:share.ID, remote:'1'})
            el('qrDialog').showModal()
          }))
      }
    }
    const actions = make('div', '', 'bar')
    for (const request of share.Requests || []) {
      actions.append(button('Approve guest ' + request.slice(0,6), () => manage('/approve',{request}), 'primary'))
    }
    actions.append(button('Revoke', () => manage('/revoke'), 'danger'))
    card.append(actions)
    for (const [id,name] of Object.entries(share.Uploads || {})) {
      const row = make('p', 'Private submission · ' + name + ' ')
      row.append(button('Add to share', () => manage('/publish',{id})))
      card.append(row)
    }
    cards.append(card)
  }
  show('shares', !!state.Shares?.length)
}
async function update() {
  const next = await (await request('/status' + (owner ? '' : location.search))).json()
  const changed = next.Share !== state.Share || next.Approved !== state.Approved || next.SignedIn !== state.SignedIn
  const sharesChanged = JSON.stringify(next.Shares) !== JSON.stringify(state.Shares)
  state = next
  const active = !!state.Share && (owner ? explorerOpen : state.Approved)
  show('files', active)
  show('navigation', active && !!state.Folder)
  show('upload', active && state.Access.Upload)
  if (owner) {
    const tunnel = state.Tunnel
    text('tunnelState', tunnel.State + (tunnel.Error ? ' · ' + tunnel.Error : ''))
    el('startTunnel').disabled = !['stopped','failed'].includes(tunnel.State)
    el('stopTunnel').disabled = !['starting','running'].includes(tunnel.State)
    el('remoteURL').value = tunnel.URL
    show('remoteURL', !!tunnel.URL)
    show('copyRemote', !!tunnel.URL)
    if (sharesChanged && el('qrDialog').open) el('qrDialog').close()
    show('root', state.SignedIn && !active)
    show('network', state.SignedIn)
    if (changed && state.SignedIn) refreshIP().catch(fail)
    if (!state.SignedIn) text('error','Use the dashboard opened by the local app.')
    if (state.SignedIn && drivePicker?.options.length === 1) {
      for (const drive of state.Drives || []) drivePicker.add(new Option(drive, drive))
      drivePicker.parentElement.hidden = !state.Drives?.length
    }
    if (sharesChanged) renderShares()
    text('permissions', '')
    text('status', state.Shares?.length ? state.Shares.length + ' active share(s)' : 'Sharing is off.')
  } else {
    show('pair', !state.Share)
    text('status', state.Pending ? 'Waiting for approval.' : active ? '' : 'Pairing is required to access files.')
    text('permissions', active ? grants(state.Access) + ' · ' + expiry(state) : '')
  }
  if (!changed) return
  document.querySelectorAll('dialog[open]').forEach(dialog => dialog.close())
  items = []
  revision++
  el('list').replaceChildren()
  text('transfer','')
  if (!active) return
  history.replaceState({trail:[],root:state.Share}, '')
  if (state.Folder) await navigate([],false)
  else await refresh()
}
async function refreshIP() {
  const network = await (await request('/network')).json()
  const choices = network.Candidates || []
  const field = el('guestIP')
  el('addresses').replaceChildren(...choices.map(ip => new Option(ip, ip)))
  if (!field.value || (!field.dataset.manual && !choices.includes(field.value))) {
    field.value = network.Selected || choices[0] || ''
  }
  show('applyIP', network.LAN)
  const mode = network.LAN ? 'Active LAN address ' + network.Selected : 'Local only. Start with -lan-ip to enable LAN access.'
  text('networkNote', mode + (choices.length > 1 ? ' Choose the address on your guest’s network.' :
    choices.length ? '' : ' No LAN address detected. Enter one manually.'))
}
if (owner) {
  el('qrDialog').onclose = () => el('qr').removeAttribute('src')
  el('copyRemote').onclick = () => navigator.clipboard.writeText(state.Tunnel.URL).catch(fail)
  for (const action of ['start','stop']) {
    el(action + 'Tunnel').onclick = async () => {
      try {
        await request('/tunnel/' + action, {})
        await update()
      } catch (error) { fail(error) }
    }
  }
  el('guestIP').oninput = () => { el('guestIP').dataset.manual = 'yes' }
  el('refreshIP').onclick = () => refreshIP().catch(fail)
  el('applyIP').onclick = async () => {
    try {
      await request('/network', {ip: el('guestIP').value})
      await refreshIP()
      await update()
    } catch (error) { fail(error) }
  }
  el('noExpiry').onchange = () => {
    const minutes = el('create').elements.minutes
    if (!minutes.validity.valid) minutes.value = minutes.defaultValue
    minutes.disabled = el('noExpiry').checked
    show('expiryNote', minutes.disabled)
  }
  if (drivePicker) drivePicker.onchange = () => { el('root').elements.folder.value = drivePicker.value }
  el('changeRoot').onclick = () => {
    explorerOpen = false
    revision++
    items = []
    selected.clear()
    el('list').replaceChildren()
    show('files', false)
    show('root', true)
    el('root').elements.folder.focus()
  }
  el('newFolder').onclick = () => el('folderDialog').showModal()
  el('selected').onclick = () => shareDialog([...selected])
}
el('back').onclick = () => history.back()
el('up').onclick = () => navigate(trail.slice(0,-1)).catch(fail)
window.onpopstate = event => {
  if (!el('files').hidden && event.state?.root === state.Share) navigate(event.state.trail,false).catch(fail)
}
for (const form of document.querySelectorAll('form[action]')) {
  form.onsubmit = async event => {
    event.preventDefault()
    const data = new FormData(form)
    if (form.id === 'pair') data.set('share', invitation || '')
    if (form.id === 'create') data.set('workspace',state.Share)
    if (form.id === 'mkdir') { data.set('share',state.Share); data.set('dir',dir) }
    try {
      await request(form.action,data)
      if (form.id === 'root') {
        explorerOpen = true
        state.Share = ''
      }
      form.closest('dialog')?.close()
      form.reset()
      text('error','')
      if (form.id === 'mkdir') await refresh()
      else {
        await update()
        if (form.id === 'create') {
          selected.clear()
          render()
          el('shares').scrollIntoView()
        }
      }
    } catch (error) { fail(error) }
  }
}
el('picker').onchange = () => {
  const file = el('picker').files[0]
  if (!file) return
  const params = {name:file.name}
  if (owner) params.dir = dir
  const xhr = new XMLHttpRequest()
  xhr.open('POST',url('/upload',params))
  el('picker').disabled = true
  xhr.upload.onprogress = event => text('transfer',file.name + ' · ' + Math.round(event.loaded / event.total * 100) + '%')
  xhr.onload = () => {
    if (xhr.status !== 201) { text('transfer',xhr.responseText); return }
    text('transfer',file.name + (owner ? ' uploaded.' : ' submitted for owner review.'))
    if (owner) refresh().catch(fail)
  }
  xhr.onerror = () => text('transfer','Upload interrupted.')
  xhr.onloadend = () => { el('picker').disabled = false; el('picker').value = '' }
  xhr.send(file)
}
async function preview(item) {
  const dialog = el('preview')
  const target = el('content')
  const src = url('/preview',{id:item.ID})
  text('previewName',item.Name)
  target.textContent = 'Loading…'
  dialog.showModal()
  const response = await fetch(src)
  if (!dialog.open || el('previewName').textContent !== item.Name) {
    await response.body?.cancel()
    return
  }
  if (!response.ok) { target.textContent = await response.text(); return }
  const kind = response.headers.get('Content-Type').split('/')[0]
  if (kind === 'text') {
    target.replaceChildren(make('pre',await response.text()))
    return
  }
  const media = make(kind === 'image' ? 'img' : kind)
  media.controls = true
  media.alt = item.Name
  media.onerror = () => { target.textContent = 'Preview unavailable for this file.' }
  await response.body?.cancel()
  media.src = src
  target.replaceChildren(media)
}
el('preview').onclose = () => {
  const media = el('content').firstChild
  if (media?.src) media.removeAttribute('src')
  el('content').replaceChildren()
}
let pending
async function prepare(id) {
  const share = state.Share
  const response = await request('/delete/prepare',{share,id})
  const confirmation = await response.json()
  if (share !== state.Share) return
  pending = {share,id,token:confirmation.token}
  text('filename',confirmation.name)
  text('title', confirmation.directory ? 'Delete directory?' : 'Delete file?')
  text('deleteWarning', confirmation.directory
    ? 'This permanently deletes the directory and all files and subdirectories inside it. This cannot be undone.'
    : 'This permanently deletes the file from the PC. This cannot be undone.')
  el('warning').showModal()
}
el('warning').onclose = () => { pending = undefined }
el('confirm').onclick = async () => {
  if (!pending) return
  const confirmation = pending
  el('warning').close()
  try {
    await request('/delete/confirm',confirmation)
    text('error','')
  } catch (error) { fail(error) }
  await refresh().catch(fail)
  await update().catch(fail)
}
function startHeartbeat() {
  let sending = false
  async function heartbeat() {
    if (sending || !state.SignedIn) return
    sending = true
    try {
      await request('/heartbeat', {}, AbortSignal.timeout(3000))
    } catch {
      // Retry on the next tick without interrupting the explorer.
    } finally {
      sending = false
    }
  }
  heartbeat()
  setInterval(heartbeat, 3000)
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') heartbeat()
  })
  window.addEventListener('pageshow', event => {
    if (event.persisted) heartbeat()
  })
}
async function start() {
  if (owner && invitation) await request('/login', {code:invitation})
  await update()
  if (owner && state.SignedIn) startHeartbeat()
  setInterval(() => update().catch(fail), 3000)
}
start().catch(fail)
