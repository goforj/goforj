import {operations, parameters, parameterShape, resolve, responseCodes, sample, schemaID, schemaName, typeName} from './model.mjs'

const $ = selector => document.querySelector(selector)
const content = $('#content')
const nav = $('#nav')
const search = $('#search')
const mobile = matchMedia('(max-width:720px)')
let spec, entries, groups, schemas

function el(tag, text, cls) {
  const node = document.createElement(tag)
  if (text !== undefined) node.textContent = text
  if (cls) node.className = cls
  return node
}

function section(parent, title) {
  const block = el('section', undefined, 'section')
  block.append(el('h3', title))
  parent.append(block)
  return block
}

function pill(verb) { return el('span', verb, 'verb ' + verb.toLowerCase()) }

function link(label, href, cls) {
  const node = el('a', label, cls)
  node.href = href
  return node
}

function copyButton(value, name) {
  const button = el('button', 'Copy', 'copy')
  button.setAttribute('aria-label', 'Copy ' + name)
  button.onclick = async () => {
    try {
      await navigator.clipboard.writeText(value)
      button.textContent = 'Copied'
    } catch { button.textContent = 'Copy unavailable' }
    setTimeout(() => { button.textContent = 'Copy' }, 1500)
  }
  return button
}

function setTheme(theme) {
  document.documentElement.dataset.theme = theme
  const light = theme === 'light'
  $('#theme').textContent = light ? '☾' : '☼'
  $('#theme').setAttribute('aria-label', light ? 'Use dark theme' : 'Use light theme')
}
let savedTheme
try { savedTheme = localStorage.getItem('goforj-reference-theme') } catch {}
setTheme(savedTheme || (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark'))
$('#theme').onclick = () => {
  const theme = document.documentElement.dataset.theme === 'light' ? 'dark' : 'light'
  setTheme(theme)
  try { localStorage.setItem('goforj-reference-theme', theme) } catch {}
}

function browse(open) {
  $('#sidebar').classList.toggle('open', open)
  $('#browse').setAttribute('aria-expanded', String(open))
}
$('#browse').onclick = () => browse(!$('#sidebar').classList.contains('open'))
document.addEventListener('keydown', event => {
  if (event.key === '/' && !event.metaKey && !event.ctrlKey && !['INPUT', 'SELECT', 'TEXTAREA'].includes(document.activeElement.tagName)) {
    event.preventDefault()
    if (mobile.matches) browse(true)
    search.focus()
  } else if (event.key === 'Escape' && document.activeElement === search) {
    search.value = ''
    renderNav()
    if (mobile.matches) { browse(false); $('#browse').focus() }
    else search.blur()
  } else if (event.key === 'Enter' && document.activeElement === search) {
    nav.querySelector('a')?.click()
  }
})

function renderNav() {
  if (!groups) return
  const query = search.value.toLowerCase().trim()
  nav.replaceChildren()
  function addGroup(name, rows) {
    if (!rows.length) return
    const group = el('div', undefined, 'nav-group')
    const heading = el('h2', name)
    heading.append(el('span', rows.length, 'count'))
    group.append(heading, ...rows)
    nav.append(group)
  }
  for (const [tag, list] of groups) {
    const rows = []
    for (const entry of list) {
      const {verb, path, operation, id} = entry
      if (![tag, verb + ' ' + path, operation.summary, operation.operationId].some(v => String(v || '').toLowerCase().includes(query))) continue
      const row = link('', id, 'nav-item')
      row.title = verb + ' ' + path
      row.append(pill(verb), el('span', path, 'route-path'))
      rows.push(row)
    }
    addGroup(tag, rows)
  }
  addGroup('Schemas', Object.keys(schemas).filter(name => name.toLowerCase().includes(query)).map(name => link(name, schemaID(name), 'nav-item')))
  if (!nav.children.length) nav.append(el('p', query ? 'No matches.' : 'No endpoints or schemas.', 'empty'))
  markActive()
}

function currentID() {
  return location.hash || entries?.[0]?.id || (Object.keys(schemas || {}).length ? schemaID(Object.keys(schemas)[0]) : '')
}

function markActive() {
  const active = currentID()
  for (const row of nav.querySelectorAll('a')) {
    if (row.hash === active) row.setAttribute('aria-current', 'page')
    else row.removeAttribute('aria-current')
  }
}

function schemaType(schema, depth = 0) {
  const name = schemaName(schema?.$ref)
  if (name && Object.hasOwn(schemas, name)) return link(name, schemaID(name), 'schema-ref')
  if (schema?.$ref && depth < 12) {
    const target = resolve(spec, schema)
    if (target !== undefined) return expandSchema(schema.$ref, target, depth)
  }
  return el('span', typeName(schema), 'meta')
}

function expandSchema(label, schema, depth) {
  const details = el('details')
  const nested = el('div', undefined, 'nested')
  details.append(el('summary', label), nested)
  details.ontoggle = () => {
    if (details.open && !nested.hasChildNodes()) schemaFields(nested, schema, depth + 1)
  }
  return details
}

function field(parent, {name, schema, required, note, description}, depth = 0) {
  const row = el('div', undefined, 'field')
  const head = el('div', undefined, 'field-head')
  head.append(el('span', name, 'field-name'))
  if (note) head.append(el('span', note, 'meta'))
  if (typeName(schema)) head.append(schemaType(schema, depth))
  if (schema?.format) head.append(el('span', schema.format, 'meta'))
  if (required) head.append(el('span', 'required', 'required'))
  row.append(head)
  if (description) row.append(el('p', description, 'small'))
  if (schema?.enum) enumValues(row, schema.enum)
  if (schema && Object.hasOwn(schema, 'default')) row.append(el('p', 'Default: ' + JSON.stringify(schema.default), 'small'))
  const nestedSchema = schema && (schema.properties || schema.items !== undefined || schema.oneOf || schema.allOf || schema.anyOf || schema.additionalProperties !== undefined)
  if (nestedSchema && depth < 12) row.append(expandSchema('Details', schema, depth))
  parent.append(row)
  return row
}

function enumValues(parent, values) {
  parent.append(el('p', 'Allowed values: ' + values.map(value => JSON.stringify(value)).join(', '), 'small'))
}

function schemaFields(parent, schema, depth = 0) {
  if (schema == null) return
  if (schema.$ref) {
    parent.append(schemaType(schema, depth))
    return
  }
  if (typeof schema === 'boolean') { parent.append(el('span', typeName(schema), 'meta')); return }
  const fields = el('div', undefined, 'fields')
  function child(name, value, required) {
    field(fields, {name, schema: value, required, description: value?.description}, depth)
  }
  for (const [name, value] of Object.entries(schema.properties || {})) child(name, value, schema.required?.includes(name))
  if (schema.items !== undefined) child('items', schema.items)
  if (schema.additionalProperties !== undefined) child('additionalProperties', schema.additionalProperties)
  for (const kind of ['oneOf', 'anyOf', 'allOf']) {
    for (const [i, value] of (schema[kind] || []).entries()) child(kind + ' ' + (i + 1), value)
  }
  if (fields.children.length) parent.append(fields)
  else if (typeName(schema)) parent.append(schemaType(schema))
  if (schema.enum) enumValues(parent, schema.enum)
}

function codePanel(parent, title, value, footer) {
  const code = typeof value === 'string' && footer && !footer.includes('json') ? value : JSON.stringify(value, null, 2)
  const panel = el('div', undefined, 'panel')
  const head = el('div', undefined, 'panel-head')
  head.append(el('h4', title), copyButton(code, title))
  const pre = el('pre')
  const tokens = /("(?:\\.|[^"\\])*")(?=(\s*:))|"(?:\\.|[^"\\])*"|\b(?:true|false|null|-?\d+(?:\.\d+)?)\b/g
  let end = 0
  for (const token of code.matchAll(tokens)) {
    pre.append(code.slice(end, token.index))
    end = token.index + token[0].length
    const kind = token[0][0] === '"' ? (token[2] ? 'key' : 'str') : 'literal'
    pre.append(el('span', token[0], kind))
  }
  pre.append(code.slice(end))
  panel.append(head, pre)
  if (footer) panel.append(el('div', footer, 'panel-foot'))
  parent.append(panel)
}

function selectValue(parent, label, options, onChange) {
  if (options.length < 2) return
  const select = el('select', undefined, 'media-select')
  select.setAttribute('aria-label', label)
  for (const name of options) select.append(el('option', name))
  select.onchange = () => onChange(select.value)
  parent.append(select)
}

function showMedia(parent, examples, contentTypes, title) {
  const types = Object.keys(contentTypes || {})
  if (!types.length) return
  const details = el('div')
  function select(mime) {
    details.replaceChildren()
    examples.replaceChildren()
    const media = contentTypes[mime]
    schemaFields(details, media.schema)
    const output = sample(spec, media)
    if (output) codePanel(examples, title + ' ' + output.label, output.value, mime)
  }
  selectValue(parent, title + ' media type', types, select)
  parent.append(details)
  select(types[0])
}

function hero(group, kind, title, description) {
  const trail = el('div', group, 'crumb')
  trail.append(el('span', '/'), kind)
  content.append(trail, el('h2', title, 'title'))
  if (description) content.append(el('p', description, 'description'))
}

function parameterField(parent, name, parameter) {
  const {schema, mediaType} = parameterShape(parameter)
  const note = [parameter.in, mediaType].filter(Boolean).join(' · ')
  const row = field(parent, {...parameter, name, schema, note})
  const media = mediaType ? parameter.content[mediaType] : parameter
  const output = sample(spec, media)
  if (output?.label === 'example') row.append(el('p', 'Example: ' + JSON.stringify(output.value), 'small'))
}

function renderOperation(entry) {
  const op = entry.operation
  hero((op.tags || [])[0] || 'Endpoints', 'Endpoint', op.summary || op.operationId || entry.verb + ' ' + entry.path, op.description)
  const endpoint = el('div', undefined, 'endpoint')
  endpoint.append(pill(entry.verb), el('code', entry.path), copyButton(entry.path, 'endpoint path'))
  const columns = el('div', undefined, 'columns')
  const detail = el('div'), examples = el('div'), requestExample = el('div'), responseExample = el('div')
  examples.append(requestExample, responseExample)
  columns.append(detail, examples)
  content.append(endpoint, columns)
  if (op.deprecated) detail.append(el('p', 'Deprecated endpoint', 'small'))
  const params = parameters(spec, entry)
  if (params.length) {
    const block = section(detail, 'Parameters')
    const list = el('div', undefined, 'fields')
    for (const parameter of params) {
      parameterField(list, parameter.name || parameter.$ref, parameter)
    }
    block.append(list)
  }
  if (op.requestBody) {
    const block = section(detail, 'Request body')
    const body = resolve(spec, op.requestBody)
    if (body?.required) block.append(el('span', 'required', 'required'))
    if (body?.description || !body) block.append(el('p', body?.description || op.requestBody.$ref, 'small'))
    if (body) showMedia(block, requestExample, body.content, 'Request')
  }
  const codes = responseCodes(op.responses)
  if (codes.length) {
    const block = section(detail, 'Responses')
    const choices = el('div', undefined, 'choices'), details = el('div')
    function select(code) {
      for (const button of choices.children) button.setAttribute('aria-pressed', String(button.textContent === code))
      details.replaceChildren()
      responseExample.replaceChildren()
      const value = op.responses[code]
      const response = resolve(spec, value)
      details.append(el('p', response?.description || value?.$ref || '', 'small'))
      for (const [name, header] of Object.entries(response?.headers || {})) {
        if (name.toLowerCase() === 'content-type') continue
        parameterField(details, name, {...(resolve(spec, header) ?? header), in: 'header'})
      }
      if (response) showMedia(details, responseExample, response.content, 'Response')
    }
    for (const code of codes) {
      const button = el('button', code, 'choice')
      button.onclick = () => select(code)
      choices.append(button)
    }
    block.append(choices, details)
    select(codes[0])
  }
  const security = op.security ?? spec.security
  if (security?.length) {
    const block = section(detail, 'Authentication')
    for (const requirement of security) {
      const parts = Object.entries(requirement).map(([name, scopes]) => {
        const scheme = resolve(spec, spec.components?.securitySchemes?.[name])
        const mode = scheme?.type === 'apiKey' ? scheme.in + ' · ' + scheme.name : scheme?.scheme || scheme?.type
        return name + (mode ? ' (' + mode + ')' : '') + (scopes.length ? ' · ' + scopes.join(', ') : '')
      })
      block.append(el('p', (block.children.length > 1 ? 'or ' : '') + (parts.join(' + ') || 'Anonymous'), 'small'))
    }
  }
}

function renderPage() {
  if (!spec) return
  const id = currentID()
  content.replaceChildren()
  const entry = entries.find(item => item.id === id)
  if (entry) renderOperation(entry)
  else {
    const name = Object.keys(schemas).find(key => schemaID(key) === id)
    if (name !== undefined) {
      const schema = schemas[name]
      hero('Components', 'Schema', name, schema?.description)
      const columns = el('div', undefined, 'columns'), detail = el('div'), right = el('div')
      schemaFields(section(detail, 'Definition'), schema)
      codePanel(right, 'Schema', schema, 'application/json')
      columns.append(detail, right)
      content.append(columns)
    } else {
      hero('API Reference', 'Overview', spec.info?.title || 'API Reference', spec.info?.description)
      content.append(el('p', id ? 'This reference link could not be found.' : 'This document defines no endpoints or schemas.', 'small'))
    }
  }
  markActive()
}

$('.skip').onclick = event => { event.preventDefault(); content.focus() }
search.oninput = renderNav
nav.addEventListener('click', event => {
  if (event.target.closest('a') && mobile.matches) { browse(false); content.focus() }
})
window.addEventListener('hashchange', () => { renderPage(); window.scrollTo(0, 0) })

try {
  const response = await fetch('/openapi/doc.json')
  const data = await response.json()
  if (!response.ok) throw new Error(data.hint || data.error || 'HTTP ' + response.status)
  if (!/^3\./.test(data.openapi) || typeof data.paths !== 'object' && !data.components?.schemas) throw new Error('Expected an OpenAPI 3 document.')
  spec = data
  entries = operations(spec)
  groups = new Map((spec.tags || []).map(tag => [tag.name, []]))
  schemas = spec.components?.schemas || {}
  for (const entry of entries) {
    for (const name of new Set(entry.operation.tags?.length ? entry.operation.tags : ['Endpoints'])) {
      if (!groups.has(name)) groups.set(name, [])
      groups.get(name).push(entry)
    }
  }
  $('#api-title').textContent = spec.info?.title || 'API Reference'
  $('#version').textContent = [spec.info?.version, 'OpenAPI ' + spec.openapi].filter(Boolean).join('  ·  ')
  document.title = $('#api-title').textContent + ' · GoForj API Reference'
  renderNav()
  renderPage()
} catch (error) {
  content.replaceChildren(el('h2', 'Unable to load the API reference', 'title'), el('p', error.message, 'description'), link('View JSON', '/openapi/doc.json'))
}
