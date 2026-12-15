// Real-server smoke test for poll creation, voting, anonymous and named results, unread state, and responsive layout.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import {spawn} from 'node:child_process';
import assert from 'node:assert/strict';
const temp=fs.mkdtempSync(path.join(os.tmpdir(),'minihub-poll-smoke-'));
const reservation=net.createServer();await new Promise(r=>reservation.listen(0,'127.0.0.1',r));const port=reservation.address().port;await new Promise(r=>reservation.close(r));
const base=`http://127.0.0.1:${port}`,password='poll-test-password';
const app=spawn(process.argv[2]||'/private/tmp/minihub-polls-browser',['-addr',`127.0.0.1:${port}`,'-data',path.join(temp,'data')],{cwd:temp,env:{...process.env,MINIHUB_ADMIN_PASSWORD:password},stdio:['ignore','pipe','pipe']});
let chrome,cdp;const pause=ms=>new Promise(r=>setTimeout(r,ms));
try{
 for(let i=0;i<100;i++){try{if((await fetch(base+'/login')).ok)break}catch{}await pause(50)}
 async function login(user){const r=await fetch(base+'/api/auth/login',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({userId:user,password})});assert.equal(r.status,200);return{cookie:r.headers.get('set-cookie').split(';')[0],csrf:(await r.json()).csrfToken}}
 const admin=await login('admin');async function api(url,method='GET',body){const r=await fetch(base+url,{method,headers:{Cookie:admin.cookie,'X-CSRF-Token':admin.csrf,'Content-Type':'application/json'},...(body?{body:JSON.stringify(body)}:{})});const text=await r.text();assert.equal(r.ok,true,text);return text?JSON.parse(text):null}
 await api('/api/channels','POST',{id:'general',name:'全社',type:'public'});
 await api('/api/users','POST',{users:[{id:'bob',name:'Bob',password,role:'user'}]});const bob=await login('bob');
 await fetch(base+'/api/channels/general/join',{method:'POST',headers:{Cookie:bob.cookie,'X-CSRF-Token':bob.csrf}}).then(r=>assert.equal(r.ok,true));
 chrome=spawn(process.env.BROWSER_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',['--headless=new','--no-sandbox','--remote-debugging-port=0','--user-data-dir='+path.join(temp,'chrome'),'about:blank'],{stdio:['ignore','ignore','pipe']});
 const browserURL=await new Promise((resolve,reject)=>{let log='';const timer=setTimeout(()=>reject(Error('Chrome startup timeout')),15000);chrome.stderr.on('data',b=>{log+=b;const match=log.match(/DevTools listening on (ws:\/\/\S+)/);if(match){clearTimeout(timer);resolve(match[1])}})});
 const pages=await(await fetch('http://'+new URL(browserURL).host+'/json/list')).json();cdp=new WebSocket(pages.find(p=>p.type==='page').webSocketDebuggerUrl);await new Promise(r=>cdp.addEventListener('open',r,{once:true}));
 let seq=0;const pending=new Map(),errors=[];cdp.addEventListener('message',e=>{const m=JSON.parse(e.data);if(pending.has(m.id)){pending.get(m.id)(m);pending.delete(m.id)}if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails)});
 const send=(method,params={})=>new Promise(r=>{const id=++seq;pending.set(id,r);cdp.send(JSON.stringify({id,method,params}))});
 const run=async expression=>{const r=await send('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});if(r.result.exceptionDetails)throw Error(JSON.stringify(r.result.exceptionDetails));return r.result.result.value};
 const wait=async expression=>{for(let i=0;i<150;i++){if(await run(expression))return;await pause(50)}throw Error('timeout: '+expression)};
 await send('Runtime.enable');await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});await send('Network.setCookie',{name:admin.cookie.split('=')[0],value:admin.cookie.split('=').slice(1).join('='),url:base});await send('Page.navigate',{url:base});await wait("typeof S !== 'undefined' && S.me && S.channels.length===1 && typeof pollRenderCard==='function'");
 await run("select('general')");await wait("S.channel?.id==='general' && !$('createPoll').disabled");
 assert.equal(await run("$('participatingThreads')===null && $('threadTab')!==null && $('createSchedule')===null && $('createMenuButton')===null && $('activePollSchedules')===null"),true);
 assert.equal(await run("!$('pollScheduleNav') && !$('allPollSchedules') && !$('pollListModal') && !!$('pollModal')"),true);
 assert.equal(await run("$('createPoll').getAttribute('aria-label')==='アンケートを作成' && $('createPoll').classList.contains('fmt') && $('linkButton').nextElementSibling?.nextElementSibling===$('createPoll') && !$('pollShowVoters').checked && $('pollModalTitle').textContent==='アンケートを作成' && document.querySelector('#channelInfoPanel h3').textContent.includes('アンケート')"),true);
 // A short viewport must scroll the form body and keep the publish button on screen.
 await send('Emulation.setDeviceMetricsOverride',{width:1440,height:420,deviceScaleFactor:1,mobile:false});
 await run("$('createPoll').click()");await wait("$('pollModal').classList.contains('show')");await pause(400);
 assert.equal(await run("(()=>{const b=document.querySelector('#pollModal .modal-body'),p=$('pollPublish').getBoundingClientRect();return b.scrollHeight>b.clientHeight && getComputedStyle(b).overflowY==='auto' && p.top>=0 && p.bottom<=innerHeight})()"),true);
 await run("bootstrap.Modal.getInstance($('pollModal')).hide()");await wait("!$('pollModal').classList.contains('show') && !document.querySelector('.modal-backdrop')");
 await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false});
 await run("$('createPoll').click();$('pollQuestion').value='昼食は？';document.querySelectorAll('#pollOptions input')[0].value='和食';document.querySelectorAll('#pollOptions input')[1].value='洋食';$('pollMultiple').checked=true;$('pollForm').requestSubmit()");
 await wait("S.msgs.some(m=>m.pollRef) && document.querySelector('.poll-card .poll-choice')");
 // The author's own announcement must not mark the channel as unread.
 await pause(300);await wait("(S.read.get('general')?.unreadCount||0)===0 && !document.querySelector('#messages .unread-line') && document.querySelector('#messages .poll-mode')?.textContent==='匿名'");
 assert.equal(await run("S.msgs.find(m=>m.pollRef).text.startsWith('アンケートを開始しました: ') && document.querySelector('#messages .poll-card').getAttribute('aria-label').startsWith('アンケート: ') && document.querySelector('#messages .poll-vote-form button').textContent==='回答する'"),true);
 await run("S.msgs.find(m=>m.pollRef).text='投票を開始しました: 昼食は？';render()");
 await wait("document.querySelector('#messages .message .text')?.textContent.includes('アンケートを開始しました: 昼食は？') && !document.querySelector('#messages .message .text')?.textContent.includes('投票を開始しました')");
 await wait("document.querySelector('.poll-card')?.textContent.includes('回答者 0人')");
 await run("document.querySelectorAll('.poll-card .poll-choice input')[0].click();document.querySelectorAll('.poll-card .poll-choice input')[1].click();document.querySelector('.poll-vote-form button').click()");
 await wait("document.querySelector('.poll-card').textContent.includes('回答者 1人')");
 assert.equal(await run("document.querySelector('.poll-card').textContent.includes('総選択数 2票')"),true);
 await run("document.querySelectorAll('.poll-card .poll-choice input')[0].click();document.querySelector('.poll-vote-form button').click()");await wait("document.querySelector('.poll-card').textContent.includes('総選択数 1票')");
 await run("document.querySelectorAll('.poll-card .poll-choice input')[0].click();document.querySelectorAll('.poll-card .poll-choice input')[0].focus()");const pollID=await run("S.msgs.find(m=>m.pollRef).pollRef.id");const vote=await fetch(base+'/api/polls/'+pollID+'/vote',{method:'PUT',headers:{Cookie:bob.cookie,'X-CSRF-Token':bob.csrf,'Content-Type':'application/json'},body:JSON.stringify({revision:0,optionIds:['o1']})});assert.equal(vote.ok,true,await vote.text());await wait("document.querySelector('.poll-card')?.textContent.includes('回答者 2人')");assert.equal(await run("document.querySelectorAll('.poll-card .poll-choice input')[0].checked && document.activeElement===document.querySelectorAll('.poll-card .poll-choice input')[0]"),true);
 // Jumping from the channel info must scroll only the message list: the page layout and the panel header stay put.
 const layoutOK="(()=>{const app=document.querySelector('.app'),p=$('channelInfoPanel'),r=p.getBoundingClientRect(),c=$('channelInfoClose').getBoundingClientRect(),t=$('title').getBoundingClientRect();const shifted=[];for(let n=$('messages').parentElement;n;n=n.parentElement)if(n.scrollTop)shifted.push((n.className||n.tagName)+':'+n.scrollTop);return {ok:!shifted.length&&app.scrollTop===0&&p.scrollTop===0&&document.scrollingElement.scrollTop===0&&r.top===0&&Math.round(r.bottom)===innerHeight&&Math.round(r.right)===innerWidth&&c.top>=0&&c.bottom<=innerHeight&&t.top>=0,appScroll:app.scrollTop,shifted,panelScroll:p.scrollTop,rect:[r.top,r.bottom,r.left,r.right],close:[c.top,c.bottom]}})()";
 const checkLayout=async label=>{await pause(150);const l=await run(layoutOK);assert.equal(l.ok,true,label+': '+JSON.stringify(l))};
 const panelHidden="getComputedStyle($('channelInfoPanel')).display==='none'";
 // The channel info list jumps to the announcement in the message list instead of opening a cramped card.
 const announcementSeq=await run("S.msgs.find(m=>m.pollRef).seq");
 await wait("document.querySelector('#activePolls .poll-side-item')");
 // Headless Chrome does not reproduce the smooth-scroll shift, so record every scrollIntoView: any call may move .app.
 await run("window.__scrollIntoViewCalls=0;const original=Element.prototype.scrollIntoView;Element.prototype.scrollIntoView=function(...args){window.__scrollIntoViewCalls++;return original.apply(this,args)}");
 await run("document.querySelector('#activePolls .poll-side-item').click()");
 await wait(`document.querySelector('#messages .message[data-seq="${announcementSeq}"]')?.classList.contains('notification-target')`);
 await pause(600);await checkLayout('jump to loaded poll');
 assert.equal(await run("window.__scrollIntoViewCalls"),0,'jump to loaded poll must scroll only the message list');
 assert.equal(await run("!document.querySelector('#activePolls .poll-card') && !document.querySelector('#activePolls .poll-side-item').hasAttribute('aria-expanded')"),true,'poll card must not open in the channel info panel');
 const pollHost="document.querySelector('#messages .poll-card-host[data-poll-id]')";
 await run(`${pollHost}.querySelector('.poll-vote-form button').click()`);
 await wait(`${pollHost}.querySelector('.poll-vote-form')?.dataset.saved==='["o1","o2"]' && !${pollHost}.querySelector('.poll-vote-form button')?.disabled`);
 // A refresh already in flight must not discard a choice changed while it waits for the API.
 await run(`(()=>{const host=${pollHost},original=api;window.__pollRefreshPending=true;window.__pollGate=new Promise(r=>window.__releasePoll=r);api=async(...args)=>{const result=await original(...args);if(String(args[0]).startsWith('/api/polls/')&&!args[1]){api=original;await window.__pollGate}return result};host.querySelector('.poll-vote-form').dataset.stale='1';pollRenderCard(host,host.dataset.pollId).finally(()=>{window.__pollRefreshPending=false})})()`);
 await run(`${pollHost}.querySelectorAll('.poll-vote-form input')[0].click();window.__releasePoll()`);
 await wait(`!window.__pollRefreshPending && !${pollHost}.querySelector('.poll-vote-form').dataset.stale`);
 assert.equal(await run(`!${pollHost}.querySelectorAll('.poll-vote-form input')[0].checked && ${pollHost}.querySelectorAll('.poll-vote-form input')[1].checked`),true,'in-flight refresh discarded the changed choice');
 await run(`${pollHost}.querySelectorAll('.poll-vote-form input')[0].click()`); // back to the saved choice
 await run(`${pollHost}.querySelectorAll('.poll-vote-form input')[0].click()`);
 await run("window.pollChannelSelected()");
 await run("document.dispatchEvent(new Event('poll-reconnect'))");
 await wait(`document.querySelector('#activePolls .poll-side-item') && ${pollHost}.querySelector('.poll-card') && !${pollHost}.querySelectorAll('.poll-vote-form input')[0].checked`);
 await api('/api/channels','POST',{id:'other',name:'別チャンネル',type:'public'});await wait("S.channels.length===2");
 await run("select('other')");await wait("S.channel?.id==='other' && $('activePolls').textContent.includes('受付中のアンケートはありません')");
 await run("select('general')");await wait("S.channel?.id==='general' && document.querySelector('#activePolls .poll-side-item')");
 await wait("document.querySelector('.poll-card')");
 // Named poll: voters stay hidden until the vote count is hovered or focused.
 await run("$('createPoll').click();$('pollQuestion').value='記名の質問';document.querySelectorAll('#pollOptions input')[0].value='はい';document.querySelectorAll('#pollOptions input')[1].value='いいえ';$('pollShowVoters').checked=true;$('pollForm').requestSubmit()");
 await wait("S.msgs.filter(m=>m.pollRef).length===2 && document.querySelectorAll('#messages .poll-card').length===2 && !$('pollModal').classList.contains('show')");
 await pause(300);await wait("(S.read.get('general')?.unreadCount||0)===0 && !document.querySelector('#messages .unread-line')");
 const namedID=await run("S.msgs.filter(m=>m.pollRef).at(-1).pollRef.id");
 const namedVote=await fetch(base+'/api/polls/'+namedID+'/vote',{method:'PUT',headers:{Cookie:bob.cookie,'X-CSRF-Token':bob.csrf,'Content-Type':'application/json'},body:JSON.stringify({revision:0,optionIds:['o1']})});assert.equal(namedVote.ok,true,await namedVote.text());
 const namedCard="[...document.querySelectorAll('#messages .poll-card')].at(-1)";
 await wait(`${namedCard}.querySelector('.poll-voters-trigger')`);
 assert.equal(await run(`${namedCard}.querySelector('.poll-mode-named')?.textContent==='記名' && !document.querySelector('#messages .poll-card').querySelector('.poll-voters-trigger') && ${namedCard}.querySelectorAll('.poll-voters-trigger').length===1`),true);
 assert.equal(await run(`(()=>{const t=${namedCard}.querySelector('.poll-voters-trigger'),tip=${namedCard}.querySelector('.poll-voters-tooltip');return getComputedStyle(tip).display==='none'&&t.getAttribute('aria-describedby')===tip.id&&tip.getAttribute('role')==='tooltip'})()`),true);
 await run(`${namedCard}.querySelector('.poll-voters-trigger').focus()`);
 assert.equal(await run(`(()=>{const tip=${namedCard}.querySelector('.poll-voters-tooltip');return getComputedStyle(tip).display==='grid'&&tip.textContent.includes('Bob')&&tip.textContent.includes('はい · 1人')})()`),true);
 await run("document.activeElement.blur()");
 const box=await run(`(()=>{const t=${namedCard}.querySelector('.poll-voters-trigger');t.scrollIntoView({block:'center'});const r=t.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
 await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:box.x,y:box.y});
 await wait(`getComputedStyle(${namedCard}.querySelector('.poll-voters-tooltip')).display==='grid'`);
 await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:1,y:1});
 // Each choice is listed once, with its count and bar in the same row.
 assert.equal(await run(`(()=>{const c=${namedCard};return c.querySelectorAll('.poll-option').length===2&&c.querySelectorAll('.poll-option .poll-bar').length===2&&!c.querySelector('.poll-results')&&[...c.querySelectorAll('.poll-choice-text')].filter(x=>x.textContent==='はい').length===1&&c.querySelector('.poll-summary').textContent.startsWith('回答者 1人')})()`),true,'choices must be listed once');
 // Clicking the voter count opens the tooltip without toggling the choice.
 await run(`${namedCard}.querySelector('.poll-voters-trigger').click()`);
 assert.equal(await run(`![...${namedCard}.querySelectorAll('.poll-choice input')].some(i=>i.checked)`),true,'voter count click toggled a choice');
 // A closed poll shows results only and marks the viewer's own choice.
 await run(`${namedCard}.querySelectorAll('.poll-choice input')[1].click();${namedCard}.querySelector('.poll-vote-form button').click()`);
 await wait(`${namedCard}.querySelector('.poll-vote-form')?.dataset.saved==='["o2"]'`);
 const namedPoll=await api('/api/polls/'+namedID);await api('/api/polls/'+namedID+'/close','POST',{revision:namedPoll.poll.revision});
 await wait(`${namedCard}.querySelector('.poll-status')?.textContent==='終了'`);
 assert.equal(await run(`(()=>{const c=${namedCard},rows=c.querySelectorAll('.poll-option');return !c.querySelector('.poll-vote-form input')&&!c.querySelector('.poll-vote-form button')&&rows.length===2&&!rows[0].classList.contains('poll-choice-mine')&&rows[1].classList.contains('poll-choice-mine')&&rows[1].querySelector('.poll-mine-mark')?.getAttribute('aria-label')==='あなたの回答'})()`),true,'closed poll must show results only');
 // An announcement outside the loaded history is loaded around its seq before the jump.
 for(let i=0;i<120;i++)await api('/api/channels/general/messages','POST',{text:'履歴 '+i});
 await run("select('other')");await wait("S.channel?.id==='other'");
 await run("select('general')");await wait(`S.channel?.id==='general' && S.msgs.length>0 && !S.msgs.some(m=>m.seq===${announcementSeq}) && document.querySelector('#activePolls .poll-side-item')`);
 await run("$('headerPollChip').click()");await pause(300); // the reported path: header poll button, then the list item
 await run("window.__scrollIntoViewCalls=0;document.querySelector('#activePolls .poll-side-item').click()");
 await wait(`(()=>{const m=document.querySelector('#messages .message[data-seq="${announcementSeq}"]'),r=m?.getBoundingClientRect(),v=$('messages').getBoundingClientRect();return m?.classList.contains('notification-target')&&r.top<v.bottom&&r.bottom>v.top})()`);
 await pause(600);await checkLayout('jump to older poll');
 assert.equal(await run("window.__scrollIntoViewCalls"),0,'jump to older poll must scroll only the message list');
 await run("$('channelInfoClose').click()");assert.equal(await run(panelHidden),true,'channel info must close after a jump');
 await run("$('channelInfoToggle').click()");await checkLayout('reopen after jump');
 // The header poll and member buttons reveal the channel info column without scrolling the page layout.
 await wait("!$('headerPollChip').classList.contains('hidden')");
 await run("$('headerPollChip').click()");await checkLayout('poll chip');
 assert.equal(await run("$('activePolls').contains(document.activeElement)"),true);
 await run("$('channelInfoClose').click()");assert.equal(await run(panelHidden),true);
 await run("$('headerPollChip').click()");await checkLayout('poll chip after collapse');
 await run("$('headerMemberChip').click()");await checkLayout('member chip');
 assert.equal(await run("document.activeElement===$('memberSearch')"),true);
 // The AI canvas shares the right column: the header buttons close it instead of pushing the panel off screen.
 const openCanvas="$('aiCanvasPanel').classList.remove('hidden');document.querySelector('.app').classList.add('canvas-open')";
 await run(openCanvas);assert.equal(await run(panelHidden),true);
 await run("$('headerPollChip').click()");await checkLayout('poll chip with canvas');
 assert.equal(await run("$('aiCanvasPanel').classList.contains('hidden') && !document.querySelector('.app').classList.contains('canvas-open')"),true);
 await run(openCanvas);await run("$('headerMemberChip').click()");await checkLayout('member chip with canvas');
 await run(openCanvas);await run("$('channelInfoToggle').click()");await checkLayout('channel info toggle with canvas');
 assert.equal(await run("$('aiCanvasPanel').classList.contains('hidden') && $('channelInfoToggle').getAttribute('aria-expanded')==='true'"),true);
 await run("$('channelInfoToggle').click()");assert.equal(await run(panelHidden),true);
 await run("$('channelInfoToggle').click()");await checkLayout('channel info toggle');
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});assert.equal(await run("document.querySelector('.poll-card').getBoundingClientRect().width <= window.innerWidth"),true);
 await run("$('channelInfoToggle').click()");await wait("$('channelInfoPanel').classList.contains('show')");
 await run("document.querySelector('#activePolls .poll-side-item').click()");await wait(`!$('channelInfoPanel').classList.contains('show') && document.querySelector('#messages .message[data-seq="${announcementSeq}"]')?.classList.contains('notification-target')`);
 assert.equal(await run(`document.querySelector('#messages .message[data-seq="${announcementSeq}"] .poll-card').getBoundingClientRect().width <= window.innerWidth`),true);
 assert.equal(errors.length,0,JSON.stringify(errors));await wait("!$('pollModal').classList.contains('show') && !document.querySelector('.modal-backdrop')");const shot=await send('Page.captureScreenshot',{format:'png'});fs.writeFileSync(path.join(temp,'poll-mobile.png'),Buffer.from(shot.result.data,'base64'));console.log('PASS: poll create, answer, change, anonymous and named results, author unread state, jump from channel info, mobile layout');console.log('Screenshot: '+path.join(temp,'poll-mobile.png'));
}finally{cdp?.close();chrome?.kill();app.kill();}
