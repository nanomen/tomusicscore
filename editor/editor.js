import {parseScore, serialize, scoreCopy, guitarVerse, guitarVerseSelector, inside, describe, simpleRhythm, editNote} from './model.js';
import {guitarGuide, playingHint} from './guitar.js';
import {Player} from './player.js';

const el=id=>document.getElementById(id);
let score=null, current='', filename='score.musicxml', selected=0, page=1, pages=0, busy=false;
let xmlMode=false, rawBaseline='', noteDraft=false, highlights=new Set(), worker, sequence=0;
let guide=null;
const previous=[], following=[], pending=new Map();
const frame=el('sheet');

// The sandboxed frame has no script permission. Verovio's SVG still supports
// hit testing through the parent document, including on a very narrow screen.
const frameDoc=frame.contentDocument;
const policy=frameDoc.createElement('meta');
policy.httpEquiv='Content-Security-Policy';
policy.content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'";
frameDoc.head.append(policy);
const frameStyle=frameDoc.createElement('style');
frameStyle.textContent='body{margin:0}body>svg{display:block;width:100%;height:auto}g.pick{cursor:pointer;pointer-events:bounding-box}g.pick:hover{fill:#a25b11;color:#a25b11}g.selected{fill:#246e52!important;color:#246e52!important;stroke:#246e52}g.sounding{fill:#c36516!important;color:#c36516!important;stroke:#c36516}g.placeholder{display:none}.guitar-symbol{fill:#245440;cursor:pointer}.guitar-symbol .chord-box{fill:#eff5ed;stroke:#729780;stroke-width:14}.guitar-symbol text{font-weight:500}.guitar-symbol.chord-label text{font-weight:700}.guitar-symbol:hover{fill:#a25b11}';
frameDoc.head.append(frameStyle);

function engine(action,params={}) {
  if (!worker) {
    worker=new Worker('/editor-assets/engrave.js',{type:'module'});
    worker.onmessage=({data})=>{
      const task=pending.get(data.request);
      if (!task) return;
      pending.delete(data.request);
      if (data.error) task.reject(Error(data.error)); else task.resolve(data.result);
    };
    worker.onerror=()=>{
      for (const task of pending.values()) task.reject(Error('Не удалось загрузить нотный движок. Обновите страницу.'));
      pending.clear(); worker.terminate(); worker=null;
    };
  }
  return new Promise((resolve,reject)=>{
    const request=++sequence;
    pending.set(request,{resolve,reject});
    worker.postMessage({request,action,...params});
  });
}

function say(text,error=false) {
  el('message').textContent=text;
  el('message').classList.toggle('error',error);
}
const clock=s=>Math.floor(s/60)+':'+String(Math.floor(s%60)).padStart(2,'0');
const player=new Player((position,duration,playing,active)=>{
  el('clock').textContent=clock(position)+(duration?' / '+clock(duration):'');
  el('seek').max=duration; el('seek').value=position;
  el('seek').disabled=!duration || busy || noteDraft;
  el('play').textContent=playing?'Пауза':'Слушать';
  el('stop').disabled=!playing && position===0;
  for (const id of highlights) if (!active.has(id)) frameDoc.getElementById(id)?.classList.remove('sounding');
  for (const id of active) if (!highlights.has(id)) frameDoc.getElementById(id)?.classList.add('sounding');
  highlights=new Set(active);
});
const rawDraft=()=>xmlMode && el('source').value!==rawBaseline;

function controls() {
  const draft=rawDraft() || noteDraft, locked=busy || draft;
  el('open').disabled=locked;
  el('download').disabled=!score || locked;
  el('guitar-mode').disabled=!score || locked;
  el('guitar-download').hidden=!el('guitar-mode').checked;
  el('guitar-key').hidden=!el('guitar-mode').checked;
  el('guitar-download').disabled=!score || locked;
  el('undo').disabled=!previous.length || locked;
  el('redo').disabled=!following.length || locked;
  el('view-score').disabled=locked;
  el('view-xml').disabled=locked;
  el('play').disabled=locked;
  el('seek').disabled=locked || !player.data;
  el('prev-page').disabled=locked || page<=1;
  el('next-page').disabled=locked || page>=pages;
  el('prev-note').disabled=locked || selected<=0;
  el('next-note').disabled=locked || selected>=((score?.notes.length || 0)-1);
  el('fields').disabled=!score || busy;
  el('apply-note').disabled=!noteDraft || busy;
  el('discard-note').hidden=!noteDraft;
  el('source').readOnly=busy;
  el('apply-xml').disabled=busy || !rawDraft();
  el('discard-xml').disabled=busy || !rawDraft();
}

async function task(fn) {
  if (busy) return;
  busy=true; controls();
  try { await fn(); }
  catch (error) {say(error.message || 'Не удалось выполнить действие.',true);}
  finally {busy=false; controls();}
}

function view(raw) {
  xmlMode=raw;
  el('notation').hidden=raw; el('xml-pane').hidden=!raw;
  el('view-xml').setAttribute('aria-pressed',raw);
  el('view-score').setAttribute('aria-pressed',!raw);
  if (raw) {
    player.pause();
    el('source').value=current;
    // The textarea normalizes CRLF even when the imported XML uses Windows line endings.
    rawBaseline=el('source').value;
  }
  controls();
}
function showSheet(layout) {
  const parsed=new DOMParser().parseFromString(layout.svg,'image/svg+xml');
  if (parsed.documentElement.localName!=='svg') throw Error('Не удалось вывести нотный стан.');
  const svg=frameDoc.importNode(parsed.documentElement,true);
  for (const unsafe of svg.querySelectorAll('script,foreignObject,animate,animateMotion,animateTransform,set')) unsafe.remove();
  for (const link of svg.querySelectorAll('a')) link.replaceWith(...link.childNodes);
  frameDoc.body.replaceChildren(svg);
  for (const node of svg.querySelectorAll('g.note,g.rest,g.mRest')) {
    if (score.byId.has(node.id)) node.classList.add('pick');
  }
  for (const verse of svg.querySelectorAll('g.verse')) {
    const title=verse.querySelector('title.labelAttr'), prefix=guitarVerse+' ';
    if (!title?.textContent.startsWith(prefix)) continue;
    const id=title.textContent.slice(prefix.length);
    if (!guide.labels.has(id)) continue;
    verse.classList.add('guitar-symbol');
    verse.dataset.noteId=id;
    title.textContent='Играть '+guide.labels.get(id);
    if (guide.chordLabels.has(id)) {
      verse.classList.add('chord-label');
      const bounds=verse.getBBox(), pad=bounds.height*0.1;
      const box=frameDoc.createElementNS(svg.namespaceURI,'rect');
      box.setAttribute('class','chord-box');
      box.setAttribute('x',bounds.x-pad); box.setAttribute('y',bounds.y);
      box.setAttribute('width',bounds.width+2*pad); box.setAttribute('height',bounds.height);
      box.setAttribute('rx',pad);
      verse.prepend(box);
    }
  }
  page=layout.page; pages=layout.total;
  el('page-label').textContent='Страница '+page+' из '+pages;
  for (const id of highlights) frameDoc.getElementById(id)?.classList.add('sounding');
  frameDoc.getElementById(score.notes[selected].id)?.classList.add('selected');
  resizeFrame();
}
function resizeFrame() {
  const svg=frameDoc.body.querySelector('svg');
  if (svg) frame.style.height=Math.ceil(svg.getBoundingClientRect().height+2)+'px';
}
new ResizeObserver(resizeFrame).observe(el('sheet-scroll'));

function showGuitarHint() {
  const hint=el('guitar-mode').checked && playingHint(guide.byNote.get(score.notes[selected].id));
  el('guitar-hint').hidden=!hint;
  if (!hint) return;
  el('guitar-pitch').textContent=hint.pitch ? hint.pitch+' · '+hint.position : '';
  el('guitar-chord').textContent=hint.chord ? hint.source+' · '+hint.chord : '';
  if (!hint.chord && hint.notes.includes(' · ')) el('guitar-chord').textContent='Вместе · '+hint.notes;
  el('guitar-shape').hidden=!hint.shape;
  if (hint.shape) {
    const row=el('guitar-frets');
    row.replaceChildren(row.firstElementChild);
    for (const fret of hint.shape) {
      const cell=document.createElement('td');
      cell.textContent=fret===null ? '×' : fret;
      row.append(cell);
    }
  }
}

function fillFields() {
  const item=score.notes[selected], n=item.node, pitch=inside(n,'pitch');
  el('selection-title').textContent=describe(item);
  showGuitarHint();
  const partName=Array.from(score.doc.querySelectorAll('score-part')).find(p=>p.id===item.part.id)?.querySelector('part-name')?.textContent;
  el('location').textContent=[partName || item.part.id,'Такт '+item.measure.getAttribute('number'),inside(n,'voice') && 'Голос '+inside(n,'voice').textContent].filter(Boolean).join(' · ');
  for (const id of ['step','alter','octave']) el(id).disabled=!pitch;
  el('alter').querySelector('[data-extra]')?.remove();
  if (pitch) {
    el('step').value=inside(pitch,'step')?.textContent || 'C';
    const alteration=inside(pitch,'alter')?.textContent || '0';
    if (!Array.from(el('alter').options).some(o=>o.value===alteration)) {
      const opt=new Option(alteration,alteration);opt.dataset.extra='1';el('alter').add(opt);
    }
    el('alter').value=alteration;
    el('octave').value=inside(pitch,'octave')?.textContent || '0';
  } else {el('step').selectedIndex=-1; el('alter').selectedIndex=-1; el('octave').value='';}
  const quick=simpleRhythm(n);
  el('rhythm').value=inside(n,'type')?.textContent || '';
  el('dot').checked=!!inside(n,'dot');
  el('rhythm').disabled=!quick; el('dot').disabled=!quick;
  el('edit-hint').textContent=quick?'':'Для правки ритма этой записи откройте вкладку MusicXML.';
  noteDraft=false;
  controls();
}

function remember(stack,text) {
  stack.push(text);
  let size=0;
  for (let i=stack.length-1;i>=0;i--) {
    size+=stack[i].length;
    if (i<stack.length-1 && (size>8_000_000 || stack.length-i>25)) {stack.splice(0,i+1);break;}
  }
}

async function display(text,{kind='edit',name=filename,index=selected}={}) {
  const candidate=parseScore(text);
  const chosen=Math.max(0,Math.min(index,candidate.notes.length-1));
  player.pause();
  const nextGuide=guitarGuide(candidate);
  const xml=scoreCopy(candidate,el('guitar-mode').checked ? nextGuide : null,{engrave:true});
  const layout=await engine('load',{xml,focus:candidate.notes[chosen].id});
  if (kind==='open') {previous.length=0;following.length=0;}
  if (kind==='edit' && text!==current) {remember(previous,current);following.length=0;}
  if (kind==='undo') {previous.pop();remember(following,current);}
  if (kind==='redo') {following.pop();remember(previous,current);}
  score=candidate; guide=nextGuide; current=text; filename=name; selected=chosen;
  el('filename').textContent=filename;
  el('studio').hidden=false; el('guitar-demo').hidden=true;
  player.setScore(null);
  view(false); showSheet(layout); fillFields();
}

async function select(index,turnPage) {
  if (!score || busy || noteDraft || index<0 || index>=score.notes.length) return;
  const item=score.notes[index], oldId=score.notes[selected].id;
  await task(async()=>{
    const layout=turnPage && !frameDoc.getElementById(item.id) ? await engine('page',{focus:item.id}) : null;
    frameDoc.getElementById(oldId)?.classList.remove('selected');
    selected=index;
    if (layout) showSheet(layout); else frameDoc.getElementById(item.id)?.classList.add('selected');
    fillFields(); say('');
  });
}
frameDoc.addEventListener('click',event=>{
  const id=event.target.closest?.('g.guitar-symbol')?.dataset.noteId || event.target.closest?.('g.pick')?.id;
  if (id && score.byId.has(id)) select(score.byId.get(id).index,false);
});
el('guitar-mode').onchange=()=>task(async()=>{
  const toggle=el('guitar-mode');
  try {
    const xml=scoreCopy(score,toggle.checked ? guide : null,{engrave:true});
    showSheet(await engine('load',{xml,focus:score.notes[selected].id}));
    showGuitarHint();
  } catch (error) {toggle.checked=!toggle.checked; throw error;}
});
el('prev-note').onclick=()=>select(selected-1,true);
el('next-note').onclick=()=>select(selected+1,true);
function turn(number) {
  task(async()=>{
    const layout=await engine('page',{page:number});
    showSheet(layout);
    const first=frameDoc.querySelector('g.pick');
    if (first) {
      frameDoc.getElementById(score.notes[selected].id)?.classList.remove('selected');
      selected=score.byId.get(first.id).index;
      first.classList.add('selected'); fillFields();
    }
  });
}
el('prev-page').onclick=()=>turn(page-1);
el('next-page').onclick=()=>turn(page+1);
el('note-form').oninput=()=>{noteDraft=true;player.pause();controls();};
el('discard-note').onclick=()=>{fillFields();say('');};
el('note-form').onsubmit=event=>{
  event.preventDefault();
  task(async()=>{
    const copy=parseScore(current), n=copy.notes[selected].node;
    const oldDuration=inside(n,'duration')?.textContent;
    const oldType=inside(n,'type')?.textContent, oldDot=!!inside(n,'dot');
    editNote(n,{step:el('step').value,alter:Number(el('alter').value),octave:Number(el('octave').value),type:el('rhythm').value,dotted:el('dot').checked});
    const changedRhythm=oldDuration!==inside(n,'duration')?.textContent || oldType!==inside(n,'type')?.textContent || oldDot!==!!inside(n,'dot');
    await display(serialize(copy.doc));
    say(changedRhythm?'Длительность изменена. Проверьте сумму длительностей в этом такте.':'Правка применена.');
  });
};
el('view-score').onclick=()=>view(false);
el('view-xml').onclick=()=>view(true);
el('source').oninput=controls;
el('discard-xml').onclick=()=>{el('source').value=current; say(''); controls();};
el('apply-xml').onclick=()=>task(async()=>{await display(el('source').value); say('MusicXML применён.');});
el('undo').onclick=()=>task(async()=>{await display(previous.at(-1),{kind:'undo'});say('Правка отменена.');});
el('redo').onclick=()=>task(async()=>{await display(following.at(-1),{kind:'redo'});say('Правка повторена.');});

el('play').onclick=()=>task(async()=>{
  if (player.playing) {player.pause();return;}
  await player.unlock();
  if (!player.data) {say('Подготавливаем звук…');player.setScore(await engine('audio'));}
  player.start(); say('');
});
el('stop').onclick=()=>player.stop();
el('seek').oninput=()=>player.seek(Number(el('seek').value));
window.addEventListener('pagehide',()=>player.stop());
function downloadXML(text,suffix) {
  const blob=new Blob([text],{type:'application/vnd.recordare.musicxml+xml;charset=utf-8'});
  const url=URL.createObjectURL(blob), a=document.createElement('a');
  a.href=url; a.download=filename.replace(/\.(xml|musicxml)$/i,'').replace(/-(edited|guitar)$/,'')+suffix+'.musicxml';
  document.body.append(a); a.click(); a.remove();
  setTimeout(()=>URL.revokeObjectURL(url),1000);
}
el('download').onclick=()=>{
  const annotated=score.doc.querySelector(guitarVerseSelector);
  downloadXML(annotated ? scoreCopy(score,guide) : current,'-edited');
};
el('guitar-download').onclick=()=>downloadXML(scoreCopy(score,guide),'-guitar');
el('open').onchange=()=>{
  const file=el('open').files[0];el('open').value='';
  if (!file) return;
  task(async()=>{say('Открываем партитуру…');await display(await file.text(),{kind:'open',name:file.name,index:0});say('');});
};
async function initialize() {
  const search=new URLSearchParams(location.search), job=search.get('job'), name=search.get('file');
  let url, label;
  if (search.has('example')) {label=search.get('example')==='guitar' ? 'guitar.musicxml' : 'melody.musicxml';url='/examples/'+label;}
  else if (job && /^[0-9a-f]{32}$/.test(job) && /^score(?:-\d+)?\.musicxml$/.test(name || '')) {
    url='/v1/jobs/'+job+'/files/'+name;label=name;
    el('back').href='/#'+job;el('back').textContent='К результатам';
  } else if (job || name) {say('Некорректная ссылка на партитуру.',true);return;}
  else {el('guitar-demo').hidden=false;say('Откройте файл .musicxml или .xml, чтобы увидеть и прослушать ноты.');return;}
  await task(async()=>{
    say('Открываем партитуру…');
    const response=await fetch(url);
    if (!response.ok) throw Error('Исходный файл недоступен. Проверьте ссылку или откройте скачанный MusicXML.');
    await display(await response.text(),{kind:'open',name:label,index:0});say('');
  });
}
initialize();
