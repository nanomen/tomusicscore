// Keep the source document as MusicXML. The engraving engine receives a separate
// serialization with stable note IDs for hit testing and playback highlighting.
export const beats = {whole:4, half:2, quarter:1, eighth:0.5, '16th':0.25, '32nd':0.125, '64th':0.0625};
export const names = {C:'До', D:'Ре', E:'Ми', F:'Фа', G:'Соль', A:'Ля', B:'Си'};
export const inside = (node, tag) => Array.from(node.children).find(el => el.localName === tag);
const all = (node, tag) => Array.from(node.getElementsByTagNameNS('*', tag));

export function parseScore(text) {
  if (/<!ENTITY\s/i.test(text)) throw Error('Объявления ENTITY в MusicXML не поддерживаются.');
  const doc = new DOMParser().parseFromString(text, 'application/xml');
  const error = doc.getElementsByTagName('parsererror')[0];
  if (error) throw Error('Ошибка XML. '+error.textContent.trim().slice(0,300));
  if (doc.documentElement.localName !== 'score-partwise') throw Error('Нужен документ MusicXML с корневым элементом score-partwise.');
  const used = new Set(Array.from(doc.querySelectorAll('[id]'), e => e.id));
  const notes = [], byId = new Map();
  let counter = 0;
  for (const part of doc.documentElement.children) {
    if (part.localName !== 'part') continue;
    for (const measure of part.children) {
      if (measure.localName !== 'measure') continue;
      for (const node of measure.children) {
        if (node.localName !== 'note') continue;
        let id = node.getAttribute('id');
        if (id && byId.has(id)) throw Error('Повторяется идентификатор ноты '+id+'.');
        if (!id) {
          do { id = 'tomusicscore-n'+(++counter); } while (used.has(id));
        }
        const item = {id, node, measure, part, index:notes.length};
        notes.push(item); byId.set(id,item);
      }
    }
  }
  if (!notes.length) throw Error('В партитуре нет нот или пауз.');
  return {doc, notes, byId};
}

export function serialize(doc) {
  const body=new XMLSerializer().serializeToString(doc).replace(/^<\?xml\s+[^?]*\?>\s*/i,'');
  return '<?xml version="1.0" encoding="UTF-8"?>\n'+body;
}

export const guitarVerse = 'tomusicscore guitar';
// Older exports used the previous product name for the same generated verse.
export const guitarVerseSelector = 'lyric[name="'+guitarVerse+'"], lyric[name="Partitura guitar"]';

export function scoreCopy(score,guide,{engrave=false}={}) {
  const doc=score.doc.cloneNode(true);
  // Refresh our own annotations when a previously annotated file is reopened.
  for (const verse of doc.querySelectorAll(guitarVerseSelector)) verse.remove();
  let index=0;
  for (const part of doc.documentElement.children) {
    if (part.localName!=='part') continue;
    let verseNumber=1;
    if (guide) {
      for (const verse of part.querySelectorAll('lyric')) {
        const n=Number(verse.getAttribute('number'));
        verseNumber=Math.max(verseNumber,(Number.isSafeInteger(n) && n>0 ? n : 1)+1);
      }
    }
    for (const measure of part.children) {
      if (measure.localName!=='measure') continue;
      for (const node of measure.children) {
        if (node.localName!=='note') continue;
        const id=score.notes[index++].id;
        if (engrave && !node.hasAttribute('id')) node.setAttribute('id',id);
        const label=guide?.labels.get(id);
        if (!label) continue;
        const verse=doc.createElementNS(node.namespaceURI,'lyric');
        verse.setAttribute('name',engrave ? guitarVerse+' '+id : guitarVerse);
        verse.setAttribute('number',verseNumber);
        verse.setAttribute('placement','below');
        put(verse,'syllabic','single');
        const text=put(verse,'text',label);
        if (guide.chordLabels.has(id)) text.setAttribute('font-weight','bold');
        node.insertBefore(verse,inside(node,'play') || inside(node,'listen') || null);
      }
    }
  }
  return serialize(doc);
}

function put(parent, tag, value, beforeTags = []) {
  let child = inside(parent,tag);
  if (!child) {
    child = parent.ownerDocument.createElementNS(parent.namespaceURI,tag);
    parent.insertBefore(child,Array.from(parent.children).find(e => beforeTags.includes(e.localName)) || null);
  }
  child.textContent = value;
  return child;
}

function changePitch(note, step, alter, octave) {
  const pitch = inside(note,'pitch');
  if (!pitch) return;
  if (!Object.hasOwn(names,step) || !Number.isFinite(alter) || !Number.isInteger(octave) || octave<0 || octave>9)
    throw Error('Проверьте ноту, альтерацию и октаву.');
  if (step===inside(pitch,'step')?.textContent && alter===Number(inside(pitch,'alter')?.textContent || 0) && octave===Number(inside(pitch,'octave')?.textContent)) return;
  put(pitch,'step',step,['alter','octave']);
  if (alter) put(pitch,'alter',alter,['octave']); else inside(pitch,'alter')?.remove();
  put(pitch,'octave',octave);
  const signs = {'-2':'flat-flat','-1':'flat',0:'natural',1:'sharp',2:'double-sharp'};
  if (signs[alter]) put(note,'accidental',signs[alter],['time-modification','stem','notehead','notehead-text','staff','beam','notations','lyric','play','listen']);
}

// Quick rhythm changes are for regular, sequential notes/rests. Cross-voice
// offsets, beams and tuplets can be edited together in the source view.
export function simpleRhythm(note) {
  const measure = note.parentNode;
  const type = inside(note,'type')?.textContent;
  if (!beats[type] || !inside(note,'duration') || inside(note,'rest')?.getAttribute('measure')==='yes') return false;
  if (measure.querySelector('backup,forward,chord,grace,cue,time-modification,beam,tie,tied,tuplet,figured-bass,sound[divisions]') ||
      all(note,'dot').length>1) return false;
  const voices = new Set(all(measure,'voice').map(el=>el.textContent));
  const changes = all(measure,'divisions');
  if (voices.size>1 || changes.length>1) return false;
  if (changes.length && !(changes[0].compareDocumentPosition(measure.querySelector('note')) & Node.DOCUMENT_POSITION_FOLLOWING)) return false;
  return Number.isSafeInteger(activeDivisions(note)) && activeDivisions(note)>0;
}

function activeDivisions(note) {
  let measure = note.parentNode;
  while (measure) {
    const changes = all(measure,'divisions');
    if (changes.length) return Number(changes.at(-1).textContent);
    measure = measure.previousElementSibling;
  }
  return 0;
}

function leadingAttributes(measure) {
  for (const el of measure.children) {
    if (el.localName==='attributes') return el;
    if (['note','backup','forward','direction','harmony'].includes(el.localName)) break;
  }
  const attrs = measure.ownerDocument.createElementNS(measure.namespaceURI,'attributes');
  measure.insertBefore(attrs,Array.from(measure.children).find(e=>!['print','barline'].includes(e.localName)) || null);
  return attrs;
}

function writeDivisions(attrs,n) {
  put(attrs,'divisions',n,['key','time','staves','part-symbol','instruments','clef','staff-details','transpose','for-part','directive','measure-style']);
}

function changeRhythm(note,type,dotted) {
  const oldType = inside(note,'type');
  if (!simpleRhythm(note) || (oldType.textContent===type && Boolean(inside(note,'dot'))===dotted)) return;
  if (!Object.hasOwn(beats,type)) throw Error('Неизвестная длительность.');
  const measure = note.parentNode, divisions = activeDivisions(note);
  const length = beats[type]*(dotted ? 1.5 : 1);
  let factor = 1;
  while (!Number.isInteger(divisions*length*factor)) factor *= 2;
  if (factor>1) {
    // Scope the increased resolution to this measure; restore the previous
    // resolution before the next measure's first timed event.
    const next = measure.nextElementSibling;
    if (next?.localName==='measure') {
      const nextAttrs = leadingAttributes(next);
      if (!inside(nextAttrs,'divisions')) writeDivisions(nextAttrs,divisions);
    }
    const current = all(measure,'divisions')[0];
    writeDivisions(current?.parentNode || leadingAttributes(measure),divisions*factor);
    for (const el of measure.querySelectorAll('duration,offset')) el.textContent=Number(el.textContent)*factor;
    for (const el of measure.querySelectorAll('note[attack],note[release]')) {
      for (const name of ['attack','release']) if (el.hasAttribute(name)) el.setAttribute(name,Number(el.getAttribute(name))*factor);
    }
  }
  inside(note,'duration').textContent = divisions*factor*length;
  oldType.textContent = type;
  if (dotted && !inside(note,'dot')) oldType.after(note.ownerDocument.createElementNS(note.namespaceURI,'dot'));
  if (!dotted) inside(note,'dot')?.remove();
}

export function editNote(note,values) {
  changePitch(note,values.step,values.alter,values.octave);
  changeRhythm(note,values.type,values.dotted);
}

export function describe(item) {
  const pitch=inside(item.node,'pitch');
  if (!pitch) return inside(item.node,'rest') ? 'Пауза' : 'Ударный инструмент';
  const alter=Number(inside(pitch,'alter')?.textContent || 0);
  const sign=({'-2':'𝄫','-1':'♭',0:'',1:'♯',2:'𝄪'})[alter] ?? '('+alter+')';
  return (names[inside(pitch,'step')?.textContent] || '?')+sign+' '+(inside(pitch,'octave')?.textContent || '');
}
