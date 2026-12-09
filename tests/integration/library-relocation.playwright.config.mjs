import {resolve} from 'node:path';
export default {testDir:import.meta.dirname,testMatch:'library-relocation.spec.mjs',outputDir:resolve(import.meta.dirname,'../../../../.local/library-relocation/e2e'),workers:1,timeout:600000,use:{browserName:'chromium',channel:'chrome',headless:true,viewport:{width:1440,height:960},actionTimeout:20000,trace:'on',screenshot:'on'},reporter:'list'};
