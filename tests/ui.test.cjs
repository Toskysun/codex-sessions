const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');const os=require('node:os');const path=require('node:path');const {spawn}=require('node:child_process');const {chromium}=require('playwright');
test('default empty selection, pagination, scoped selection, preview and continued conversation conversion',async()=>{
 const root=fs.mkdtempSync(path.join(os.tmpdir(),'codex-sessions-ui-'));const home=path.join(root,'home');fs.mkdirSync(path.join(home,'sessions'),{recursive:true});
 fs.writeFileSync(path.join(home,'config.toml'),'model_provider = "example"\n[model_providers.example]\nname = "Example"\n');
 fs.writeFileSync(path.join(home,'sessions','legacy-rollout.jsonl'),'{"legacy":"unsupported"}\n');
 for(let i=0;i<125;i++){const file=path.join(home,'sessions',`${i}.jsonl`);fs.writeFileSync(file,JSON.stringify({type:'session_meta',payload:{id:`session-${i}`,cwd:'fixture',model_provider:'openai'}})+'\n'+JSON.stringify({type:'response_item',payload:{type:'message',role:'user',content:[{text:'Test preview message'}]}})+'\n');const date=new Date(Date.now()-120000-i*1000);fs.utimesSync(file,date,date);}
 const child=spawn(path.resolve('dist/codex-sessions.exe'),['--home',home,'--data',path.join(root,'backups'),'--no-browser'],{windowsHide:true});
 let browser;try{
 const url=await new Promise((resolve,reject)=>{let out='';const timer=setTimeout(()=>reject(Error('startup timeout')),15000);child.stdout.on('data',d=>{out+=d;const m=out.match(/http:\/\/127\.0\.0\.1:\d+\/#\w+/);if(m){clearTimeout(timer);resolve(m[0]);}});child.on('error',reject);});
 browser=await chromium.launch({channel:'msedge',headless:true});const page=await browser.newPage({viewport:{width:1280,height:850}});const errors=[];page.on('pageerror',e=>errors.push(e.message));await page.goto(url);await page.waitForFunction(()=>document.querySelectorAll('.row').length===60);
 assert.equal(await page.locator('#list input[type=checkbox]:checked').count(),0);assert.equal(await page.locator('#convert').isDisabled(),true);
 assert.equal(await page.locator('#status').isVisible(),false,'scan warnings must not open the blocking popup');
 assert.equal(await page.locator('#scan-warnings').isVisible(),true);assert.equal(await page.locator('#scan-warnings').getAttribute('open'),null);
 await page.locator('#scan-warning-summary').click();await page.getByText('legacy-rollout.jsonl: no session_meta in the first 8 lines',{exact:true}).waitFor();await page.locator('#scan-warning-summary').click();
 assert.equal(await page.locator('select#target').count(),1);assert.equal(await page.locator('input#target').count(),0);
 assert.deepEqual(await page.locator('#target option').evaluateAll(items=>items.map(item=>item.value)),['custom','example','openai']);
 await page.locator('#target').selectOption('example');await page.locator('#refresh').click();await page.waitForFunction(()=>document.querySelector('#home').textContent.includes('example')&&document.querySelector('#target').value==='example');
 await page.locator('#target').selectOption('openai');assert.equal(await page.locator('#target').inputValue(),'openai');await page.locator('#target').selectOption('custom');
 await page.locator('[data-recent="5"]').click();assert.equal(await page.locator('#list input[type=checkbox]:checked').count(),5);
 await page.locator('#search').fill('session-124');await page.locator('[data-recent="5"]').click();assert.equal(await page.locator('#selected').textContent(),'已选 1 条');await page.locator('.session').click();await page.getByText('Test preview message',{exact:true}).waitFor();
 await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:{writeText:async value=>{window.copied=value}}}));
 await page.click('#resume-copy');
 assert.equal(await page.evaluate(()=>window.copied),'codex resume session-124');
 await page.route('**/api/resume',route=>route.fulfill({json:{ok:true}}));
 const request=page.waitForRequest('**/api/resume');
 await page.click('#resume-open');
 assert.deepEqual((await request).postDataJSON(),{id:'session-124'});
 await page.check('#resume-no-daemon');
 await page.click('#resume-copy');
 assert.equal(await page.evaluate(()=>window.copied),'codex resume --no-daemon session-124');
 const independent=page.waitForRequest('**/api/resume');
 await page.click('#resume-open');
 assert.deepEqual((await independent).postDataJSON(),{id:'session-124',noDaemon:true});
 await page.locator('#convert').click();await page.locator('#proceed').click();await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已完成'));
 assert.match(fs.readFileSync(path.join(home,'sessions','124.jsonl'),'utf8'),/"model_provider":"custom"/);assert.match(fs.readFileSync(path.join(home,'sessions','0.jsonl'),'utf8'),/"model_provider":"openai"/);
 const continued=JSON.stringify({type:'response_item',payload:{type:'message',role:'assistant',content:[{text:'Continued after changing provider'}]}})+'\n';
 const converted=path.join(home,'sessions','124.jsonl');fs.appendFileSync(converted,continued);const old=new Date(Date.now()-120000);fs.utimesSync(converted,old,old);
 await page.locator('#refresh').click();await page.locator('#target').selectOption('openai');await page.locator('[data-recent="5"]').click();
 await page.locator('#convert').click();await page.locator('#proceed').click();await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('已完成')&&!document.querySelector('#refresh').disabled);
 assert.match(fs.readFileSync(converted,'utf8'),/"model_provider":"openai"/);assert.ok(fs.readFileSync(converted,'utf8').endsWith(continued));
 await page.locator('.session').click();await page.getByText('Continued after changing provider',{exact:true}).waitFor();
 await page.locator('#tab-preview').click();await page.locator('#search').fill('');await page.locator('#clear').click();await page.screenshot({path:'dist/preview.png',fullPage:true});await page.locator('#theme').click();assert.equal(await page.locator('html').getAttribute('data-theme'),'dark');await page.screenshot({path:'dist/preview-dark.png',fullPage:true});await page.setViewportSize({width:390,height:844});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);assert.deepEqual(errors,[]);
 }finally{if(browser)await browser.close();child.kill();}
});
