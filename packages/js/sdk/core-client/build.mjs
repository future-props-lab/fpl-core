import {copyFile} from 'node:fs/promises';
await copyFile(new URL('../../../../contracts/http/openapi.d.ts', import.meta.url), new URL('./schema.d.ts', import.meta.url));
