'use strict'
// What the pages of the simulated devices share. A page defines show(),
// which draws the state, and calls start().
const $ = id => document.getElementById(id)
const el = (tag, props = {}, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e }
let state, source, number = 1, log = []

async function act(action) {
  $('problem').hidden = true
  try {
    const r = await fetch(`api/devices/${number}/actions`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(action) })
    if (!r.ok) throw new Error((await r.text()).trim())
    state = await r.json(); refresh()
  } catch (e) { complain(e.message); if (state) refresh() }
}
function complain(text) { $('problem').textContent = text; $('problem').hidden = false }

// Controls: a label, and how to show the state in the control.
const updates = []
function row(parent, label, ...controls) { $(parent).append(el('div', { className: 'row' }, el('span', { textContent: label }), el('span', {}, ...controls))) }
function toggle(parent, label, key, name = key) {
  const box = el('input', { type: 'checkbox', ariaLabel: label, onchange: () => act({ do: name, on: box.checked }) })
  updates.push(() => { box.checked = state[key] }); row(parent, label, box)
}
function amount(parent, label, key, low, high, unit, name = key) {
  const box = el('input', { type: 'number', min: low, max: high, ariaLabel: label, onchange: () => act({ do: name, value: +box.value }) })
  updates.push(() => { if (document.activeElement !== box) box.value = state[key] }); row(parent, label, box, unit)
}
const button = (text, action) => el('button', { type: 'button', textContent: text, onclick: () => act(action) })
function linkControls(parent) {
  toggle(parent, 'Answers the network', 'communicating', 'communications')
  amount(parent, 'Requests lost', 'loss', 0, 100, '%')
  amount(parent, 'Slow to answer', 'delayMs', 0, 60000, 'ms', 'delay')
}
function facts(id, list) {
  $(id).replaceChildren(...list.flatMap(([k, v, c = '']) => [el('dt', { textContent: k }), el('dd', { className: c, textContent: v })]))
}
function table(id, heads, rows) {
  $(id).replaceChildren(el('thead', {}, el('tr', {}, ...heads.map(h => el('th', { textContent: h })))),
    el('tbody', {}, ...rows.map(r => el('tr', {}, ...r.map(c => c instanceof Node ? el('td', {}, c) : el('td', { textContent: c }))))))
}
function refresh() { updates.forEach(f => f()); show() }

function showLog() {
  const only = $('only').checked
  $('log').replaceChildren(...log.filter(e => !only || e.request === 'set' || e.result !== 'NoError').slice(-100).reverse().map(line))
  if (!$('log').children.length) $('log').append(el('p', { className: 'dim', textContent: 'Nothing yet.' }))
}
function line(e) {
  const objects = e.objects || []
  return el('div', {}, el('span', { className: 'dim', textContent: new Date(e.time).toLocaleTimeString([], { hour12: false }), title: 'from ' + e.from }),
    el('span', { textContent: e.request }), el('span', { className: e.result === 'NoError' ? 'good' : 'bad', textContent: e.result }),
    el('span', { className: 'what' }, ...objects.slice(0, 12).map(o => el('div', { textContent: o })), ...(objects.length > 12 ? [el('div', { textContent: `and ${objects.length - 12} more` })] : [])))
}

function connect() {
  source?.close(); log = []; showLog(); state = null
  source = new EventSource(`api/devices/${number}/events`)
  source.onmessage = e => {
    const m = JSON.parse(e.data)
    if (m.log) { const last = log.at(-1)?.seq || 0; log = log.concat(m.log.filter(x => x.seq > last)).slice(-400); showLog() }
    if (m.state) { state = m.state; refresh() }
    if ($('problem').dataset.lost) { delete $('problem').dataset.lost; $('problem').hidden = true }
  }
  source.onerror = () => { complain('Lost the connection to the simulator.'); $('problem').dataset.lost = 1 }
}
async function start(what) {
  $('only').onchange = showLog
  $('clear').onclick = () => { log = []; showLog() }
  try {
    const devices = await (await fetch('api/devices')).json()
    $('device').append(...devices.map((d, i) => el('option', { value: i + 1, textContent: d.name })))
    $('chooser').hidden = devices.length < 2
    const choose = () => { number = +$('device').value; $('address').textContent = `${what}, SNMP on UDP ${devices[number - 1].address}`; connect() }
    $('device').onchange = choose; choose()
  } catch (e) { complain(e.message) }
}
