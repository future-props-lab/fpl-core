import createClient from 'openapi-fetch';

// The application supplies its endpoint and transport, including session handling.
export function createCoreClient(options) {
  return createClient(options);
}
