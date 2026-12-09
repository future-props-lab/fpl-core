import {resolve} from 'node:path';
export default {testDir:import.meta.dirname,testMatch:'legacy-library-relocation.spec.mjs',outputDir:resolve(import.meta.dirname,'../../../../.local/library-relocation/legacy-e2e'),workers:1,timeout:360000,use:{browserName:'chromium',channel:'chrome',headless:true,viewport:{width:1440,height:960},actionTimeout:30000,trace:'on',screenshot:'on'},reporter:'list'};
