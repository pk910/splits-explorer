// Lets node run the TypeScript sources directly, for the unit tests and the
// parity tool: resolves the "~/" alias of tsconfig.json and import paths
// written without an extension, compiles TypeScript with the compiler the
// project already has, and loads schema.graphql as text like the bundler.
import { existsSync, readFileSync, statSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { dirname, resolve as resolvePath } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

import ts from 'typescript'

const src = resolvePath(dirname(fileURLToPath(import.meta.url)), '../src')

const withExtension = (path) => {
  if (existsSync(path) && statSync(path).isFile()) return path
  const found = ['.ts', '.tsx', '.js', '/index.ts'].find((ext) =>
    existsSync(path + ext),
  )
  return found ? path + found : undefined
}

const compilerOptions = {
  module: ts.ModuleKind.ESNext,
  target: ts.ScriptTarget.ES2022,
  jsx: ts.JsxEmit.ReactJSX,
  // Imports that are only used as types are dropped, as the bundler does.
  verbatimModuleSyntax: false,
}

registerHooks({
  resolve(specifier, context, nextResolve) {
    const path = specifier.startsWith('~/')
      ? resolvePath(src, specifier.slice(2))
      : specifier.startsWith('.') && context.parentURL?.startsWith('file:')
        ? resolvePath(dirname(fileURLToPath(context.parentURL)), specifier)
        : undefined
    const file = path && withExtension(path)
    return nextResolve(file ? pathToFileURL(file).href : specifier, context)
  },

  load(url, context, nextLoad) {
    if (url.endsWith('.graphql')) {
      const text = readFileSync(fileURLToPath(url), 'utf8')
      return {
        format: 'module',
        shortCircuit: true,
        source: `export default ${JSON.stringify(text)}`,
      }
    }
    if (/\.(ts|tsx|mts)$/.test(url) && !url.includes('/node_modules/')) {
      const fileName = fileURLToPath(url)
      const { outputText } = ts.transpileModule(
        readFileSync(fileName, 'utf8'),
        {
          compilerOptions,
          fileName,
        },
      )
      return { format: 'module', shortCircuit: true, source: outputText }
    }
    return nextLoad(url, context)
  },
})
