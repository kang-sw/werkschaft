// "worker-source:<relative .ts path>" imports resolve, at build time, to the
// bundled ES module text of that file as a string (build.mjs workerSource
// plugin). The bridge hands that text to a blob: module Worker, so the
// Worker bootstrap ships inside the single inlined bridge module.
declare module "worker-source:*" {
  const source: string;
  export default source;
}
