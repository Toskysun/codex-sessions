const {spawn}=require('node:child_process');
const fs=require('node:fs'),os=require('node:os'),path=require('node:path');
const assert=require('node:assert/strict');
const {chromium}=require('playwright');
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
(async()=>{
 const root=fs.mkdtempSync(path.join(os.tmpdir(),'codex-desktop-'));
 const home=path.join(root,'home'),data=path.join(root,'data');
 fs.mkdirSync(path.join(home,'sessions'),{recursive:true});
 const rollout=path.join(home,'sessions','sample.jsonl');
 fs.writeFileSync(rollout,JSON.stringify({type:'session_meta',payload:{id:'native-sample',cwd:'D:/Projects/website',model_provider:'openai'}})+'\n'+JSON.stringify({type:'response_item',payload:{type:'message',role:'user',content:[{text:'帮我优化会话列表的选择交互'}]}})+'\n');
 const old=new Date(Date.now()-300000);fs.utimesSync(rollout,old,old);
 fs.writeFileSync(path.join(home,'sessions','legacy-rollout.jsonl'),'{"legacy":true}\n');
 const child=spawn(path.resolve('dist/codex-sessions-test.exe'),['--home',home,'--data',data],{windowsHide:false});
 let browser;
 try {
  for(let i=0;i<60;i++){try{if((await fetch('http://127.0.0.1:9337/json/version')).ok)break;}catch{}await pause(500);}
  browser=await chromium.connectOverCDP('http://127.0.0.1:9337');
  const context=browser.contexts()[0];const page=context.pages()[0]||await context.waitForEvent('page');
  await page.waitForSelector('.cs-row',{timeout:15000});
  await page.waitForFunction(()=>innerWidth<=1180&&innerHeight<=760);
  assert.equal(await page.locator('#status').isVisible(),false);
  assert.equal(await page.locator('#scan-warnings').getAttribute('open'),null);
  await page.locator('.session').click();
  await page.screenshot({path:'dist/desktop-preview.png'});
  console.log('NATIVE_SESSIONS_OK',await page.title(),await page.evaluate(()=>({width:innerWidth,height:innerHeight})));
  await page.locator('#tab-projects').click();
  await page.getByRole('button',{name:'website · D:/Projects/website · 1 条会话',exact:true}).click();
  await page.locator('.session').click();
  await page.getByText('帮我优化会话列表的选择交互',{exact:true}).waitFor();
  assert.equal(await page.locator('body').getAttribute('data-page'),'projects');
  await page.screenshot({path:'dist/projects-desktop-preview.png'});
  console.log('NATIVE_PROJECTS_OK');
  page.on('dialog',dialog=>dialog.accept());
  await page.locator('#tab-accounts').click();
  await page.locator('#account-files').setInputFiles({name:'Native.json',mimeType:'application/json',buffer:Buffer.from(JSON.stringify({OPENAI_API_KEY:'NATIVE_TEST_KEY'}))});
  await page.waitForFunction(()=>document.querySelectorAll('.cs-account-row').length===1);
  await page.getByRole('button',{name:'切换到此账号',exact:true}).click();
  await page.waitForFunction(()=>document.querySelector('#account-current').textContent==='Native');
  assert.equal(JSON.parse(fs.readFileSync(path.join(home,'auth.json'),'utf8')).OPENAI_API_KEY,'NATIVE_TEST_KEY');
  if (await page.locator('#status').isVisible()) await page.locator('#notice-close').click();
  await page.screenshot({path:'dist/accounts-desktop-preview.png'});
  console.log('NATIVE_ACCOUNTS_OK');
  const closer=spawn('powershell',['-NoProfile','-Command',`$p=Get-Process -Id ${child.pid};for($i=0;$i -lt 30 -and $p.MainWindowHandle -eq 0;$i++){Start-Sleep -Milliseconds 200;$p.Refresh()};if(-not $p.CloseMainWindow()){exit 2}`],{windowsHide:true});
  const closeCode=await new Promise(resolve=>closer.on('exit',resolve));assert.equal(closeCode,0);
  for(let i=0;i<30&&child.exitCode===null;i++)await pause(200);
  assert.equal(child.exitCode,0,'native close should terminate the app');
  console.log('NATIVE_CLOSE_OK');
 }catch(error){console.error(error);process.exitCode=1;}
 finally{if(browser)await browser.close();if(child.exitCode===null)child.kill();}
})();
