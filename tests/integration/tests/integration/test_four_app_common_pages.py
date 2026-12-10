"""Current shared APIs belong to the selected embedded application."""
from pathlib import Path
import os,sys
import pytest
ROOT=Path(__file__).resolve().parents[2];sys.path.insert(0,str(ROOT/'scripts'))
from go_page_fixture import Fixture,APPS
selected=os.environ.get('FPL_PAGE_APPLICATION')
if selected and selected not in APPS:raise ValueError('Unknown application')
@pytest.mark.parametrize('application',[pytest.param(app,marks=pytest.mark.twp('four-common-pages.'+app)) for app in ([selected] if selected else list(APPS))])
def test_common_capabilities(application,twp_evidence):
 f=Fixture(applications=[application])
 try:
  f.prepare();app=f.apps[application]
  for path in ['/v1/auth/me','/v1/core/identity/me','/v1/core/model-providers','/v1/app/file-projects','/v1/files','/v1/file-folders']:
   result,_=f.request(app['origin'],app['cookies'],'GET',path);assert isinstance(result,(dict,list))
  twp_evidence.attach(f.directory/'go-versions.json',mime='application/json')
  twp_evidence.step('Current native shared APIs','Identity, model catalog and native file scope use this application origin and session. Shared UI selectors have separate browser regression.')
 finally:f.close()
