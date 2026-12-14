import { createInterface } from 'node:readline'
import { pathToFileURL } from 'node:url'
import { resolve } from 'node:path'

const sdk = await import(pathToFileURL(resolve(process.argv[2], 'dist/index.js')))
const client = sdk.createZooworkClient()
const clientMethods = { ...client }
for (const [name, method] of Object.entries(client.mcpServers)) {
  clientMethods[`mcpServers.${name}`] = method.bind(client.mcpServers)
}
const lines = createInterface({ input: process.stdin, crlfDelay: Infinity })

function streamBytes(raw) {
  const bytes = new TextEncoder().encode(raw)
  return new ReadableStream({
    start(controller) {
      // Split even CRLF and multi-byte UTF-8 across chunks.
      for (let i = 0; i < bytes.length; i++) controller.enqueue(bytes.subarray(i, i + 1))
      controller.close()
    },
  })
}

function helperArgs(method, args) {
  if (method === 'parseSSE') return [streamBytes(args[0])]
  if (['assistantText', 'thinkingText', 'toolCall', 'customToolUse', 'isRunFinished', 'runOutcome'].includes(method)) {
    return [sdk.normalizeEvent(args[0])]
  }
  if (method === 'isVaultBetaUnavailable') {
    const { status, message, type, code } = args[0]
    return [new sdk.ZooworkError(status, message, type, { code })]
  }
  return args
}

for await (const line of lines) {
  try {
    const { method, args, after, iterate = false, helper = false } = JSON.parse(line)
    if (method === '__capabilities__') {
      console.log(JSON.stringify({ result: Object.keys(clientMethods).filter(name => typeof clientMethods[name] === 'function') }))
      continue
    }
    if (method === 'uploadSkill') args[0] = new TextEncoder().encode(args[0])
    if (method === 'uploadSkillVersion') args[1] = new TextEncoder().encode(args[1])
    const target = method.startsWith('mcpServers.') ? clientMethods : helper ? sdk : client
    let result = target[method](...(helper ? helperArgs(method, args) : args))
    if (after) result = (await result)[after]()
    if (iterate) {
      const items = []
      for await (const item of result) items.push(item)
      result = items
    } else {
      result = await result
    }
    if (result instanceof ReadableStream) result = new Uint8Array(await new Response(result).arrayBuffer())
    if (result instanceof Uint8Array) result = Buffer.from(result).toString('base64')
    console.log(JSON.stringify({ result: result ?? null }))
  } catch (error) {
    const result = { error: error.message }
    if (error instanceof sdk.ZooworkError) {
      result.api_error = { status: error.status, type: error.type ?? '', code: error.code ?? '',
        retryable: error.retryable, request_id: error.requestId ?? '' }
    }
    if (error instanceof sdk.ZooworkWebhookError) result.webhook_error = error.code
    console.log(JSON.stringify(result))
  }
}
