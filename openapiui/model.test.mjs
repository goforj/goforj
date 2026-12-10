import test from 'node:test'
import assert from 'node:assert/strict'
import {operations, parameters, parameterShape, resolve, responseCodes, sample, schemaName, typeName} from './assets/model.mjs'

test('operations keep distinct links and merge path parameters by name and location', () => {
  const shared = {name: 'page', in: 'query', description: 'All operations'}
  const own = {...shared, description: 'This operation'}
  const spec = {
    components: {parameters: {Page: shared}},
    paths: {'/users/{id}': {
      description: 'User lookup',
      parameters: [{$ref: '#/components/parameters/Page'}, {name: 'id', in: 'path'}],
      get: {parameters: [own, {name: 'id', in: 'header'}]}, delete: {},
    }},
  }
  const [get, del] = operations(spec)
  assert.deepEqual(parameters(spec, get), [own, {name: 'id', in: 'path'}, {name: 'id', in: 'header'}])
  assert.deepEqual(parameters(spec, del), [shared, {name: 'id', in: 'path'}])
  assert.notEqual(get.id, del.id)
  assert.equal(operations(spec).length, 2)
})

test('local references decode JSON pointers and stop at cycles or external documents', () => {
  const node = {properties: {next: {$ref: '#/components/schemas/A~1B~0C'}}}
  const spec = {components: {schemas: {'A/B~C': node, alias: {$ref: '#/components/schemas/alias'}}}}
  assert.equal(resolve(spec, node.properties.next), node)
  assert.equal(schemaName(node.properties.next.$ref), 'A/B~C')
  assert.equal(schemaName('#/components/schemas/A~1B~0C/properties'), undefined)
  for (const ref of ['#/components/schemas/alias', '#/absent', '#/toString', '#/%XX', 'external.json']) {
    assert.equal(resolve(spec, {$ref: ref}), undefined)
  }
})

test('examples preserve false and null and distinguish a schema from example data', () => {
  const spec = {components: {examples: {empty: {value: null}}, schemas: {flag: {type: 'boolean'}}}}
  assert.deepEqual(sample(spec, {example: false}), {label: 'example', value: false})
  assert.deepEqual(sample(spec, {examples: {first: {$ref: '#/components/examples/empty'}}}), {label: 'example', value: null})
  assert.deepEqual(sample(spec, {schema: {$ref: '#/components/schemas/flag'}}), {label: 'schema', value: {type: 'boolean'}})
  assert.equal(sample(spec, {}), undefined)
})

test('extensions never become operations or response choices', () => {
  const spec = {paths: {'x-template': {get: {}}, '/pets': {get: {}}}}
  assert.deepEqual(operations(spec).map(entry => entry.path), ['/pets'])
  assert.deepEqual(responseCodes({'x-owner': 'pets', default: {}, '4XX': {}, 200: {}}), ['200', 'default', '4XX'])
  assert.deepEqual(responseCodes(), [])
})

test('parameter shapes preserve schema and media encodings, including boolean schemas', () => {
  const schema = {type: 'string', enum: ['waiting', 'shipped']}
  assert.deepEqual(parameterShape({schema}), {schema, mediaType: undefined})
  assert.deepEqual(parameterShape({content: {'application/json': {schema: false}}}), {schema: false, mediaType: 'application/json'})
  assert.equal(typeName({type: 'string', nullable: true}), 'string | null')
  assert.equal(typeName({type: ['array', 'null'], items: {type: 'string'}}), 'array | null')
  assert.equal(typeName({additionalProperties: false}), 'object')
})
