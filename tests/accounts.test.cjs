const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'),os=require('node:os'),path=require('node:path');
const {spawn}=require('node:child_process');const {chromium}=require('playwright');

function auth(email,id,token){
 const claims=Buffer.from(JSON.stringify({email,sub:'user-'+email})).toString('base64url');
 return Buffer.from(JSON.stringify({auth_mode:'chatgpt',extra:'retained',tokens:{account_id:id,id_token:'h.'+claims+'.s',access_token:token,refresh_token:'refresh-'+token}})+'\n');
}
test('account batch import, rename, switch, undo and credential privacy',async()=>{
 const root=fs.mkdtempSync(path.join(os.tmpdir(),'codex-accounts-ui-'));
 const home=path.join(root,'home'),data=path.join(root,'data');fs.mkdirSync(home);
 const current=auth('personal@example.test','account-a','SECRET_A');fs.writeFileSync(path.join(home,'auth.json'),current);
 const child=spawn(path.resolve('dist/codex-sessions.exe'),['--home',home,'--data',data,'--no-browser'],{windowsHide:true});
 let browser;
 try {
  const url=await new Promise((resolve,reject)=>{let output='';const timer=setTimeout(()=>reject(Error('startup timeout')),15000);child.stdout.on('data',chunk=>{output+=chunk;const match=output.match(/http:\/\/127\.0\.0\.1:\d+\/#\w+/);if(match){clearTimeout(timer);resolve(match[0]);}});child.on('error',reject);});
  browser=await chromium.launch({channel:'msedge',headless:true});const page=await browser.newPage({viewport:{width:960,height:620}});
  // Quota traffic stays inside the test; synthetic credentials never leave the machine.
  await page.route('**/api/accounts/refresh', route => route.fulfill({json:{id:route.request().postDataJSON().id,usage:{status:'ready',plan:'plus',checked_at:new Date().toISOString(),fetched_at:new Date().toISOString(),windows:[{kind:'five_hour',label:'5 小时额度',used_percent:32,limit_seconds:18000,resets_at:new Date(Date.now()+7200000).toISOString()},{kind:'weekly',label:'周额度',used_percent:71,limit_seconds:604800,resets_at:new Date(Date.now()+172800000).toISOString()}]}}}));
  const errors=[];page.on('pageerror',error=>errors.push(error.message));page.on('dialog',dialog=>dialog.accept());
  await page.goto(url);await page.locator('#tab-accounts').click();await page.getByText('personal@example.test · 尚未保存到账号库',{exact:true}).waitFor();
  let stops=0;
  await page.route('**/api/codex/stop',route=>{
    stops++;
    assert.deepEqual(route.request().postDataJSON(),{confirm:true});
    return route.fulfill({json:{stopped:3,protected:1,failed:0}});
  });
  await page.click('#stop-codex');
  await page.click('#stop-cancel');
  assert.equal(stops,0);
  await page.click('#stop-codex');
  await page.click('#stop-confirm');
  await page.getByText('已结束 3 个进程，保留 1 个独立进程。',{exact:true}).waitFor();
  assert.equal(stops,1);
  await page.locator('#account-save-current').click();await page.locator('.cs-account-row').waitFor();
  const work=auth('work@example.test','account-b','SECRET_B'),spare=auth('spare@example.test','account-c','SECRET_C');
  await page.locator('#account-files').setInputFiles([
   {name:'Work.json',mimeType:'application/json',buffer:work},
   {name:'Spare.json',mimeType:'application/json',buffer:spare},
   {name:'Duplicate.json',mimeType:'application/json',buffer:work},
   {name:'Invalid.json',mimeType:'application/json',buffer:Buffer.from('{"password":"SHOULD_NOT_LEAK"}')}
  ]);
  await page.waitForFunction(()=>document.querySelector('#status').textContent.includes('新增 2 · 更新 0 · 重复 1 · 失败 1'));
  await page.waitForFunction(()=>document.querySelectorAll('.cs-account-row').length===3);
  assert.deepEqual(fs.readFileSync(path.join(home,'auth.json')),current,'import must not switch account');
  const listResponse=await page.evaluate(async()=>{const response=await fetch('/api/accounts',{headers:{Authorization:'Bearer '+sessionStorage.getItem('token')}});return response.text();});
  assert.ok(!listResponse.includes('SECRET_'));assert.ok(!listResponse.includes('access_token'));
  const unauthorized=await page.evaluate(async()=> (await fetch('/api/accounts')).status);assert.equal(unauthorized,401);
  const refreshed=auth('personal@example.test','account-a','FRESH_SECRET_A');fs.writeFileSync(path.join(home,'auth.json'),refreshed);
  const workRow=page.locator('.cs-account-row').filter({has:page.getByText('Work',{exact:true})});
  await workRow.getByRole('button',{name:'重命名',exact:true}).click();await page.locator('#account-name').fill('工作账号');await page.locator('#account-rename-save').click();
  const renamed=page.locator('.cs-account-row').filter({has:page.getByText('工作账号',{exact:true})});await renamed.getByRole('button',{name:'切换到此账号',exact:true}).click();
  await page.waitForFunction(()=>document.querySelector('#account-current').textContent==='工作账号');
  assert.deepEqual(fs.readFileSync(path.join(home,'auth.json')),work);
  assert.match(await page.locator('#status').innerText(), /账号已切换/);
  await page.locator('#status').waitFor({state:'hidden',timeout:6500});
  await page.locator('#account-undo').click();await page.waitForFunction(()=>document.querySelector('#account-current').textContent==='personal@example.test');
  assert.deepEqual(fs.readFileSync(path.join(home,'auth.json')),refreshed);
  await page.locator('.cs-account-row').filter({has:page.getByText('Spare',{exact:true})}).getByRole('button',{name:'删除',exact:true}).click();
  await page.waitForFunction(()=>document.querySelectorAll('.cs-account-row').length===2);
  const sealed=fs.readFileSync(path.join(data,'accounts.vault'));assert.ok(!sealed.includes(Buffer.from('SECRET_')));assert.ok(!sealed.includes(Buffer.from('work@example.test')));
  await page.locator('#notice-close').click();
  assert.equal(await page.locator('#status').isHidden(),true);
  await page.screenshot({path:'dist/accounts-preview.png',fullPage:true});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  assert.deepEqual(errors,[]);
 } finally {if(browser)await browser.close();child.kill();}
});
