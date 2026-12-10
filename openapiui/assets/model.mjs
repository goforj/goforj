const verbs = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options', 'trace'])

export function reference(document, ref) {
  if (typeof ref !== 'string' || !ref.startsWith('#/')) return undefined
  let value = document
  let pointer
  try { pointer = decodeURIComponent(ref.slice(2)) } catch { return undefined }
  for (const part of pointer.split('/')) {
    const key = part.replaceAll('~1', '/').replaceAll('~0', '~')
    if (!value || typeof value !== 'object' || !Object.hasOwn(value, key)) return undefined
    value = value[key]
  }
  return value
}

// Resolve only document-local references. A recursive schema is explored one field at a time.
export function resolve(document, value) {
  const seen = new Set()
  while (value?.$ref) {
    if (seen.has(value.$ref)) return undefined
    seen.add(value.$ref)
    value = reference(document, value.$ref)
  }
  return value
}

export function operations(document) {
  const entries = []
  for (const [path, raw] of Object.entries(document.paths || {})) {
    if (!path.startsWith('/')) continue
    const item = resolve(document, raw)
    for (const [method, operation] of Object.entries(item || {})) {
      if (!verbs.has(method) || !operation || typeof operation !== 'object') continue
      const verb = method.toUpperCase()
      entries.push({path, verb, operation, item, id: '#op/' + verb + '/' + encodeURIComponent(path)})
    }
  }
  return entries
}

export function parameters(document, entry) {
  const combined = new Map()
  for (const value of [...(entry.item.parameters || []), ...(entry.operation.parameters || [])]) {
    const param = resolve(document, value)
    if (param) combined.set(JSON.stringify([param.in, param.name]), param)
    else if (value?.$ref) combined.set(value.$ref, value)
  }
  return [...combined.values()]
}

// A Parameter Object declares either a schema or one media type with its own schema.
export function parameterShape(parameter) {
  const [mediaType, media] = Object.entries(parameter.content || {})[0] || []
  return {schema: media?.schema ?? parameter.schema, mediaType}
}

export function responseCodes(responses) {
  return Object.keys(responses || {}).filter(code => code === 'default' || /^[1-5](?:[0-9]{2}|XX)$/.test(code))
}

export function schemaID(name) { return '#schema/' + encodeURIComponent(name) }

export function schemaName(ref) {
  if (typeof ref !== 'string' || !ref.startsWith('#/components/schemas/')) return undefined
  let key
  try { key = decodeURIComponent(ref.slice('#/components/schemas/'.length)) } catch { return undefined }
  if (key.includes('/')) return undefined
  return key.replaceAll('~1', '/').replaceAll('~0', '~')
}

export function typeName(schema) {
  if (typeof schema === 'boolean') return schema ? 'any' : 'never'
  if (!schema) return ''
  if (schema.$ref) return schemaName(schema.$ref) || schema.$ref
  let types = [schema.type].flat().filter(Boolean)
  if (!types.length) {
    if (schema.items !== undefined) types = ['array']
    else if (schema.properties || schema.additionalProperties !== undefined) types = ['object']
    else return ['oneOf', 'anyOf', 'allOf'].find(key => key in schema) || ''
  }
  if (schema.nullable && !types.includes('null')) types.push('null')
  return types.join(' | ')
}

export function sample(document, media) {
  if (!media) return undefined
  if (Object.hasOwn(media, 'example')) return {label: 'example', value: media.example}
  for (const item of Object.values(media.examples || {})) {
    const example = resolve(document, item)
    if (example && Object.hasOwn(example, 'value')) return {label: 'example', value: example.value}
  }
  const schema = resolve(document, media.schema)
  if (schema && Object.hasOwn(schema, 'example')) return {label: 'example', value: schema.example}
  if (schema?.examples?.length) return {label: 'example', value: schema.examples[0]}
  if (media.schema !== undefined) return {label: 'schema', value: schema ?? media.schema}
}
