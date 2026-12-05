import type {Client, ClientOptions} from 'openapi-fetch';
import type {paths} from './schema.js';

export function createCoreClient(options: ClientOptions): Client<paths>;
