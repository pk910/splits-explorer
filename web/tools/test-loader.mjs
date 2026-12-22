// Lets node run the TypeScript sources directly, for the unit tests: resolves the "~/" alias of tsconfig.json and import paths
// written without an extension, and compiles TypeScript with the compiler
// the project already has.
import { existsSync, readFileSync, statSync } from 'node:fs'
import { createRequire, registerHooks } from 'node:module'
import { dirname, resolve as resolvePath } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

import ts from 'typescript'

// A package that ships CommonJS whose exports node cannot see by name. The
// bundler can; here each of its modules gets a wrapper that names them.
const COMMONJS_PACKAGE = '@0xsplits/splits-sdk'
const require = createRequire(import.meta.url)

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
    if (
      specifier.startsWith(COMMONJS_PACKAGE) &&
      !context.conditions.includes('require')
    )
      return { url: `commonjs:${specifier}`, shortCircuit: true }
    const path = specifier.startsWith('~/')
      ? resolvePath(src, specifier.slice(2))
      : specifier.startsWith('.') &&
          context.parentURL?.startsWith('file:') &&
          !context.parentURL.includes('/node_modules/')
        ? resolvePath(dirname(fileURLToPath(context.parentURL)), specifier)
        : undefined
    const file = path && withExtension(path)
    return nextResolve(file ? pathToFileURL(file).href : specifier, context)
  },

  load(url, context, nextLoad) {
    if (url.startsWith('commonjs:')) {
      const specifier = url.slice('commonjs:'.length)
      const names = Object.keys(require(specifier)).filter((name) =>
        /^[A-Za-z_$][\w$]*$/.test(name),
      )
      const source = [
        `import { createRequire } from 'node:module'`,
        `const all = createRequire(${JSON.stringify(import.meta.url)})(${JSON.stringify(specifier)})`,
        ...names.map((name) => `export const ${name} = all.${name}`),
      ].join('\n')
      return { format: 'module', shortCircuit: true, source }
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
