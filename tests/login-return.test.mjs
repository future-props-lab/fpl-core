import {test} from 'node:test';
import assert from 'node:assert/strict';
import {authorizationReturn} from '../web/src/features/accounts/loginReturn.ts';
test('only the canonical single application SSO request resumes after password login',()=>{
 const target='/v1/identity/authorize?application_id=dsh-presentation-workshop&state=opaque-state-12345';
 assert.equal(authorizationReturn(target),target);
 for(const value of [null,'https://else.invalid'+target,'//else.invalid'+target,'/auth/login','/v1/identity/authorize/other?application_id=x&state=opaque-state-12345',target+'#fragment',target+'&state=second',target+'&next=/other',target.replace('opaque-state-12345','short'),target.replace('opaque-state-12345','字'.repeat(43)),target.replace('application_id=dsh-presentation-workshop','application_id=')]) assert.equal(authorizationReturn(value),null,value);
 const opaque='/v1/identity/authorize?state=a%2Bopaque%2Fstate%3D012345&application_id=app';
 assert.equal(authorizationReturn(opaque),opaque);
});
