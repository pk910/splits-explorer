// schema.graphql is bundled as text (next.config.js, asset/source).
declare module '*.graphql' {
  const source: string
  export default source
}
