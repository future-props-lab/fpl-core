import base from './library-relocation.playwright.config.mjs';
export default {...base,testMatch:'visual-library-relocation.spec.mjs',timeout:600000,outputDir:new URL('../../../../.local/library-relocation/visual-e2e',import.meta.url).pathname};
