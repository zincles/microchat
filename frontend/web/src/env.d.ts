/// <reference types="vite/client" />
/// <reference types="vite-plugin-pwa/client" />

declare const __BUILD_ID__: string;

declare module "prismjs/components/prism-core.js" {
  export * from "prismjs";
}
