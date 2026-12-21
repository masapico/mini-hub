(() => {
const createModal=bootstrap.Modal.getOrCreateInstance($("pollModal"));
const optionHost=$("pollOptions");
let loadToken=0,createRequestID="",sidebarChannelID="",voterTooltipSeq=0;
const MAX_VOTER_NAMES=20;
function closeCreateModal(){const id=createRequestID;createModal.hide();setTimeout(()=>{if(createRequestID===id)createModal.hide()},800)}
function syncOptionRemoveButtons(){
  const disabled=optionHost.children.length<=2;
  for(const btn of optionHost.querySelectorAll("button"))btn.disabled=disabled;
}
function updateVisibilityNote(){
  const noteEl=$("pollVisibilityNote");
  if(!noteEl)return;
  noteEl.textContent=$("pollShowVoters")?.checked
    ?"各選択肢の回答者名がチャンネルのメンバーに表示されます。集計は回答前から公開されます。"
    :"回答者名は公開されません。集計は回答前から公開されます。";
}
function askConfirm(opts){
  return typeof window.confirmAction==="function"?window.confirmAction(opts):Promise.resolve(window.confirm(opts.message));
}
function optionInput(value=""){
  const row=document.createElement("div");row.className="poll-option-edit input-group mt-2";
  const input=document.createElement("input");input.className="form-control";input.maxLength=100;input.required=true;input.placeholder=`選択肢 ${optionHost.children.length+1}`;input.value=value;
  const remove=document.createElement("button");remove.type="button";remove.className="btn btn-outline-secondary";remove.textContent="削除";remove.onclick=()=>{if(optionHost.children.length>2){row.remove();syncOptionRemoveButtons();}};row.append(input,remove);optionHost.append(row);syncOptionRemoveButtons();
}
function canCreate(){return !!S.channel&&member(S.channel)}
function openCreate(){if(!canCreate())return;createRequestID=[...crypto.getRandomValues(new Uint8Array(16))].map(x=>x.toString(16).padStart(2,"0")).join("");$("pollForm").reset();optionHost.replaceChildren();optionInput();optionInput();syncOptionRemoveButtons();updateVisibilityNote();$("pollCreateError").textContent="";createModal.show();$("pollQuestion").focus();}
$("createPoll").onclick=openCreate;
$("addPollOption").onclick=()=>{if(optionHost.children.length<10)optionInput()};
$("pollShowVoters")?.addEventListener("change",updateVisibilityNote);
$("pollForm").onsubmit=async event=>{
  event.preventDefault();if(!canCreate())return;
  const button=$("pollPublish");button.disabled=true;$("pollCreateError").textContent="";
  try{const channelID=S.channel.id,deadline=$("pollDeadline").value;const created=await api("/api/polls",{method:"POST",body:JSON.stringify({requestId:createRequestID,channelId:channelID,question:$("pollQuestion").value,description:$("pollDescription").value,options:[...optionHost.querySelectorAll("input")].map(x=>x.value),multiple:$("pollMultiple").checked,showVoters:$("pollShowVoters").checked,deadline:deadline?new Date(deadline).toISOString():null})});closeCreateModal();
    // The announcement is the author's own post: keep it out of the unread count, as send() does.
    const seq=created?.poll?.announcementSeq;if(seq&&typeof advanceLocalRead==="function"){advanceLocalRead(channelID,seq);if(S.channel?.id===channelID&&typeof catchup==="function")catchup()}
    note("アンケートを公開しました");refreshSidebar();}
  catch(e){$("pollCreateError").textContent=e.message;}finally{button.disabled=false;}
};
function text(tag,content,className=""){const node=document.createElement(tag);node.textContent=content;if(className)node.className=className;return node}
function pollOpen(d){return d.acceptingResponses}
// Named polls reveal voters only on hover or focus, so long lists never crowd the card.
function voteCount(p,o,c){
  const label=text("span",`${c.votes}票 · ${c.percent}%`);
  const voters=p.showVoters?c.voters||[]:[];
  if(!voters.length)return label;
  const wrap=document.createElement("span");wrap.className="poll-voters-wrap";
  const tooltip=document.createElement("span");tooltip.className="poll-voters-tooltip";tooltip.setAttribute("role","tooltip");tooltip.id=`poll-voters-${++voterTooltipSeq}`;
  label.className="poll-voters-trigger";label.tabIndex=0;label.setAttribute("aria-describedby",tooltip.id);
  const list=document.createElement("span");list.className="poll-voters-list";
  for(const id of voters.slice(0,MAX_VOTER_NAMES))list.append(text("span",S.directory?.get(id)||`@${id}`));
  if(voters.length>MAX_VOTER_NAMES)list.append(text("span",`ほか${voters.length-MAX_VOTER_NAMES}人`,"poll-voters-more"));
  tooltip.append(text("b",`${o.text} · ${voters.length}人`),list);
  wrap.append(label,tooltip);return wrap;
}
// A loaded poll can be much taller than its placeholder in the channel history.
// While a jump highlights a message, the view belongs to that message, not to the bottom.
function updateChannelCard(host,update){
  const messages=host.closest("#messages");
  const keepBottom=messages&&S.highlightedMessage?.channelID!==S.channel?.id&&(S.read.get(S.channel?.id)?.unreadCount||0)===0&&messages.scrollHeight-messages.scrollTop-messages.clientHeight<=24;
  update();
  if(keepBottom)messages.scrollTop=messages.scrollHeight;
}
async function renderCard(host,id){
  if(!/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(id))return;
  host.dataset.pollId=id;const token=String(Number(host.dataset.pollLoad||0)+1);host.dataset.pollLoad=token;
  if(!host.querySelector(".poll-card"))host.replaceChildren(text("div","アンケートを読み込み中…","muted"));
  try{const d=await api("/api/polls/"+encodeURIComponent(id));if(!host.isConnected||host.dataset.pollLoad!==token)return;
    // Read the form only now: choices changed while the request was in flight must survive the redraw.
    const previous=host.querySelector(".poll-vote-form");const checked=previous?[...previous.querySelectorAll("input:checked")].map(x=>x.value):[];
    const dirty=previous&&JSON.stringify(checked)!==previous.dataset.saved;const focus=host.contains(document.activeElement)?document.activeElement?.value||"submit":"";
    updateChannelCard(host,()=>drawCard(host,d));if(dirty&&d.acceptingResponses){for(const input of host.querySelectorAll(".poll-vote-form input"))input.checked=checked.includes(input.value)}if(focus){const target=focus==="submit"?host.querySelector(".poll-vote-form button"):[...host.querySelectorAll(".poll-vote-form input")].find(input=>input.value===focus);target?.focus()}}
  catch(e){if(host.isConnected&&host.dataset.pollLoad===token)updateChannelCard(host,()=>host.replaceChildren(text("div",e.message,"text-danger")))}
}
function drawCard(host,d){
  clearTimeout(host.pollDeadlineTimer);const p=d.poll;if(d.acceptingResponses&&p.deadline){host.pollDeadlineTimer=setTimeout(()=>{if(host.isConnected)renderCard(host,p.id)},Math.min(Math.max(Date.parse(p.deadline)-Date.now()+100,100),2147483647))}host.replaceChildren();const card=document.createElement("section");card.className="poll-card";card.setAttribute("aria-label","アンケート: "+p.question);
  if(p.status==="withdrawn"){
    card.classList.add("poll-withdrawn");
    card.append(text("div","アンケートは取り消されました","poll-withdrawn-label"));
    if(d.canRestore){const button=text("button","取り消しを戻す","btn btn-outline-secondary btn-sm");button.type="button";button.onclick=async()=>{if(!await askConfirm({title:"取り消しを戻す",message:"取り消しを戻し、アンケートを再表示しますか？",confirmLabel:"元に戻す"}))return;button.disabled=true;try{drawCard(host,await api("/api/polls/"+encodeURIComponent(p.id)+"/restore",{method:"POST"}));refreshSidebar()}catch(e){button.disabled=false;note(e.message,true)}};card.append(button)}
    host.append(card);return;
  }
  const head=document.createElement("div");head.className="poll-card-head";const badges=document.createElement("span");badges.className="poll-badges";const mode=text("span",p.showVoters?"記名":"匿名","poll-mode"+(p.showVoters?" poll-mode-named":""));mode.title=p.showVoters?"回答者名がチャンネルのメンバーに表示されます":"回答者名は誰にも表示されません";badges.append(mode,text("span",pollOpen(d)?"受付中":"終了","poll-status"));head.append(text("strong",p.question),badges);card.append(head);
  if(p.description)card.append(text("p",p.description,"poll-description"));
  const form=document.createElement("form");form.className="poll-vote-form";
  const voting=d.canVote&&pollOpen(d);
  const selected=new Set(d.myResponse?.optionIds||[]);form.dataset.saved=JSON.stringify(p.options.filter(o=>selected.has(o.id)).map(o=>o.id));
  // Each option row carries its own count and bar, so the choices are listed once.
  for(const [i,o] of p.options.entries()){
    const c=d.counts[i];const row=document.createElement("div");row.className="poll-option";
    const label=document.createElement(voting?"label":"div");label.className="poll-choice";
    if(voting){const input=document.createElement("input");input.type=p.multiple?"checkbox":"radio";input.name="pollChoice";input.value=o.id;input.checked=selected.has(o.id);label.append(input)}
    else if(selected.has(o.id)){row.classList.add("poll-choice-mine");const mark=text("span","✓","poll-mine-mark");mark.setAttribute("aria-label","あなたの回答");mark.title="あなたの回答";label.append(mark)}
    label.append(text("span",o.text,"poll-choice-text"));
    // The count stays outside the label: opening the voter tooltip must not toggle the choice.
    const count=voteCount(p,o,c);count.classList.add("poll-option-count");
    const bar=document.createElement("div");bar.className="poll-bar";const fill=document.createElement("div");fill.className="poll-bar-fill";const pct=Math.max(0,Math.min(100,c.percent));fill.style.width=pct+"%";fill.style.opacity=(0.35+(pct/100)*0.65).toFixed(2);bar.append(fill);
    row.append(label,count,bar);form.append(row);
  }
  const btnGroup=document.createElement("div");btnGroup.className="d-flex align-items-center gap-2 mt-2";
  const submit=document.createElement("button");submit.className="btn btn-success btn-sm";submit.type="submit";submit.textContent=d.myResponse?"回答を変更":"回答する";submit.disabled=!d.canVote||!pollOpen(d);btnGroup.append(submit);
  if(d.myResponse&&d.canVote&&pollOpen(d)){
    const clearBtn=text("button","回答を取り消す","btn btn-outline-secondary btn-sm");clearBtn.type="button";
    clearBtn.onclick=async()=>{
      if(!await askConfirm({title:"回答を取り消す",message:"回答を取り消しますか？",confirmLabel:"取り消す",danger:true}))return;
      submit.disabled=true;clearBtn.disabled=true;error.textContent="";
      try{const next=await api("/api/polls/"+encodeURIComponent(p.id)+"/vote",{method:"PUT",body:JSON.stringify({revision:d.myResponse.seq,optionIds:[]})});drawCard(host,next);refreshSidebar()}
      catch(err){error.textContent=err.message;submit.disabled=false;clearBtn.disabled=false;if(err.message.includes("更新"))renderCard(host,p.id)}
    };
    btnGroup.append(clearBtn);
  }
  if(voting)form.append(btnGroup);
  const error=text("div","","text-danger small mt-1");form.append(error);form.onsubmit=async e=>{e.preventDefault();const ids=[...form.querySelectorAll("input:checked")].map(x=>x.value);submit.disabled=true;error.textContent="";try{const next=await api("/api/polls/"+encodeURIComponent(p.id)+"/vote",{method:"PUT",body:JSON.stringify({revision:d.myResponse?.seq||0,optionIds:ids})});drawCard(host,next);refreshSidebar()}catch(err){error.textContent=err.message;submit.disabled=false;if(err.message.includes("更新"))renderCard(host,p.id)}};card.append(form);
  const summary=text("div",`回答者 ${d.respondents}人${p.multiple?` · 総選択数 ${d.totalVotes}票`:""}${p.deadline?" · 締切 "+new Date(p.deadline).toLocaleString("ja-JP",{year:"numeric",month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit"}):""}`,"poll-summary");card.append(summary);
  if(p.multiple)card.append(text("div","複数選択のため割合の合計は100%を超えることがあります。","muted small"));
  const actions=document.createElement("div");actions.className="poll-manage-actions";
  if(d.canManage&&pollOpen(d)){const close=text("button","アンケートを締め切る","btn btn-outline-secondary btn-sm");close.type="button";close.onclick=async()=>{close.disabled=true;try{const next=await api("/api/polls/"+encodeURIComponent(p.id)+"/close",{method:"POST",body:JSON.stringify({revision:p.revision})});drawCard(host,next)}catch(e){error.textContent=e.message;close.disabled=false}};actions.append(close)}
  if(d.canWithdraw){const button=text("button","アンケートを取り消す","btn btn-outline-danger btn-sm");button.type="button";button.onclick=async()=>{if(!await askConfirm({title:"アンケートを取り消す",message:"アンケートを取り消しますか？ 回答の受付を終了し、元の内容は保存されます。",confirmLabel:"取り消す",danger:true}))return;button.disabled=true;try{drawCard(host,await api("/api/polls/"+encodeURIComponent(p.id)+"/withdraw",{method:"POST"}));refreshSidebar()}catch(e){error.textContent=e.message;button.disabled=false}};actions.append(button)}
  if(actions.childElementCount)card.append(actions);
  host.append(card);
}
window.pollRenderCard=renderCard;
function setPollChip(count){
  const chip=$("headerPollChip");if(!chip)return;
  $("headerPollCount").textContent=count;
  chip.setAttribute("aria-label",`受付中のアンケート ${count}件`);
  chip.classList.toggle("hidden",count===0);
}
async function refreshSidebar(){
  const ch=S.channel,host=$("activePolls");
  $("createPoll").disabled=!canCreate();
  if(sidebarChannelID!==ch?.id){sidebarChannelID=ch?.id||"";host.textContent="";setPollChip(0);}
  const token=++loadToken;
  if(!ch){host.textContent="チャンネルを選択してください";setPollChip(0);return;}
  if(!host.children.length)host.textContent="読み込み中…";
  try{
    const polls=await api("/api/polls?active=true&channelId="+encodeURIComponent(ch.id));
    if(token!==loadToken||S.channel?.id!==ch.id)return;
    const items=polls.filter(d=>d.acceptingResponses).map(d=>({deadline:d.poll.deadline,title:d.poll.question,data:d}));
    items.sort((a,b)=>(a.deadline?Date.parse(a.deadline):Infinity)-(b.deadline?Date.parse(b.deadline):Infinity));
    setPollChip(items.length);
    const rows=document.createDocumentFragment();
    for(const item of items.slice(0,5)){
      const d=item.data,seq=d.poll.announcementSeq;
      const entry=document.createElement("div");entry.className="poll-side-entry";entry.dataset.pollId=d.poll.id;
      const button=text("button",`アンケート · ${item.title}${d.myResponse?" · 回答済":" · 未回答"}`,"poll-side-item");
      button.type="button";button.title="メッセージ一覧のアンケートへ移動";
      // The panel is too narrow for the card: show the announcement in the message list instead.
      button.onclick=async()=>{
        if(!seq){note("アンケートの投稿が見つかりません",true);return}
        try{
          if(!await showChannelMessage(ch.id,seq,{block:"start"}))return;
          if(!desktopChannelInfo.matches)bootstrap.Offcanvas.getInstance($("channelInfoPanel"))?.hide();
        }catch(e){note(`アンケートを開けません: ${e.message}`,true)}
      };
      entry.append(button);rows.append(entry);
    }
    if(!items.length)rows.append(text("span","受付中のアンケートはありません"));
    host.replaceChildren(rows);
  }catch(e){if(token===loadToken&&S.channel?.id===ch.id)host.textContent=e.message;}
}
window.pollChannelSelected=refreshSidebar;
document.addEventListener("poll-changed",e=>{for(const host of document.querySelectorAll(`.poll-card-host[data-poll-id="${e.detail.pollId}"]`))renderCard(host,e.detail.pollId);refreshSidebar()});
document.addEventListener("poll-reconnect",()=>{refreshSidebar();for(const host of document.querySelectorAll(".poll-card-host[data-poll-id]"))renderCard(host,host.dataset.pollId)});
document.addEventListener("visibilitychange",()=>{if(document.visibilityState==="visible"){refreshSidebar();for(const host of document.querySelectorAll(".poll-card-host[data-poll-id]"))renderCard(host,host.dataset.pollId)}});
refreshSidebar();setInterval(()=>{if(S.channel)refreshSidebar()},60000);
})();
