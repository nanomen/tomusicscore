// Pitch names use international notation (B = си). Guitar positions refer to
// sounding pitches, in standard E2 A2 D3 G3 B3 E4 tuning without a capo.
import {inside} from './model.js';

const steps = ['C','D','E','F','G','A','B'];
const natural = [0,2,4,5,7,9,11];
const tuning = [40,45,50,55,59,64];
const pc = value => (value % 12 + 12) % 12;
const valueOf = (parent,tag) => inside(parent,tag)?.textContent.trim();
const defaultShift = {semitones:0,diatonic:0};

function accidental(alter) {
  if (alter === 0) return '';
  if (Number.isInteger(alter) && Math.abs(alter)<=2) return (alter>0 ? '#' : 'b').repeat(Math.abs(alter));
  return '('+(alter>0 ? '+' : '')+alter+')';
}

function pitchOf(step,alter,octave,shift) {
  const index=steps.indexOf(step);
  if (index<0 || !Number.isFinite(alter) || !Number.isFinite(octave)) return null;
  const midi=12*(octave+1)+natural[index]+alter+shift.semitones;
  let spelling=index, offset=alter;
  if (pc(shift.semitones)!==0 || shift.diatonic) {
    if (shift.diatonic!==null) spelling=((index+shift.diatonic)%7+7)%7;
    else {
      // A chromatic-only transposition gives no spelling; prefer a close
      // natural or flat spelling (as for a transposing B-flat instrument).
      spelling=natural.reduce((best,_,i)=>Math.abs(pc(midi-natural[i]+6)-6)<Math.abs(pc(midi-natural[best]+6)-6) ? i : best,0);
      if (pc(midi-natural[spelling])===1) spelling=(spelling+1)%7;
    }
    offset=pc(midi-natural[spelling]+6)-6;
  }
  return {name:steps[spelling]+accidental(offset),midi,pc:pc(midi),octave:Math.floor((midi-natural[spelling]-offset)/12)-1};
}

// Require an exact set, allowing doubled pitches. In ambiguous inversions
// (e.g. Am7/C and C6) prefer a root in the bass.
const patterns = [
  ['', [0,4,7]], ['m',[0,3,7]], ['dim',[0,3,6]], ['aug',[0,4,8]],
  ['7',[0,4,7,10]], ['maj7',[0,4,7,11]], ['m7',[0,3,7,10]], ['mMaj7',[0,3,7,11]],
  ['m7b5',[0,3,6,10]], ['dim7',[0,3,6,9]], ['sus2',[0,2,7]], ['sus4',[0,5,7]],
  ['6',[0,4,7,9]], ['m6',[0,3,7,9]], ['add9',[0,2,4,7]], ['madd9',[0,2,3,7]],
  ['9',[0,2,4,7,10]], ['maj9',[0,2,4,7,11]], ['m9',[0,2,3,7,10]], ['5',[0,7]]
];

function inferChord(pitches) {
  const unique=new Map();
  for (const p of pitches) if (!unique.has(p.pc)) unique.set(p.pc,p);
  if (unique.size<2) return null;
  const bass=pitches[0];
  const candidates=[];
  for (const root of unique.values()) {
    for (const [suffix,intervals] of patterns) {
      if (intervals.length!==unique.size || !intervals.every(i=>unique.has(pc(root.pc+i)))) continue;
      // An isolated perfect fourth is too little evidence for an inverted power chord.
      if (suffix==='5' && root.pc!==bass.pc) continue;
      const inversion=bass.pc!==root.pc ? '/'+bass.name : '';
      candidates.push({symbol:root.name+suffix+inversion,root:root.pc,bass:bass.pc,suffix});
    }
  }
  return candidates.find(c=>c.root===bass.pc) || (candidates.length===1 ? candidates[0] : null);
}

const kinds={
  major:'',minor:'m',augmented:'aug',diminished:'dim',dominant:'7','major-seventh':'maj7',
  'minor-seventh':'m7','diminished-seventh':'dim7','augmented-seventh':'aug7',
  'half-diminished':'m7b5','major-minor':'mMaj7','major-sixth':'6','minor-sixth':'m6',
  'dominant-ninth':'9','major-ninth':'maj9','minor-ninth':'m9','dominant-11th':'11',
  'major-11th':'maj11','minor-11th':'m11','dominant-13th':'13','major-13th':'maj13',
  'minor-13th':'m13','suspended-second':'sus2','suspended-fourth':'sus4',power:'5'
};

function writtenChord(node,shift) {
  const kind=inside(node,'kind');
  const key=kind?.textContent.trim();
  if (key==='none') return {symbol:'N.C.',silent:true};
  const root=inside(node,'root'), bass=inside(node,'bass');
  if (!root || node.querySelectorAll('root').length!==1) return null;
  const named=(el,prefix)=>pitchOf(valueOf(el,prefix+'-step'),Number(valueOf(el,prefix+'-alter') || 0),4,shift);
  const r=named(root,'root'), b=bass ? named(bass,'bass') : r;
  const suffix=Object.hasOwn(kinds,key) ? kinds[key] : kind?.getAttribute('text');
  if (!r || !b || suffix==null || (key==='other' && !suffix)) return null;
  let extension='';
  for (const d of Array.from(node.children).filter(el=>el.localName==='degree')) {
    const action=valueOf(d,'degree-type');
    const prefix=action==='subtract' ? 'no' : (action==='add' ? 'add' : '');
    extension+='('+prefix+accidental(Number(valueOf(d,'degree-alter') || 0))+valueOf(d,'degree-value')+')';
  }
  return {symbol:r.name+suffix+extension+(bass ? '/'+b.name : ''),root:r.pc,bass:b.pc,suffix:suffix+extension};
}

// Each template is a real six-string grip, low to high. Prefer familiar open
// shapes, then move E- or A-family barre shapes to the requested root.
const openGrips={
  '':['x32010','xx0232','022100','133211','320003','x02220'],
  m:['x02210','xx0231','022000'], '7':['x32310','xx0212','020100','320001','x02020','x21202'],
  m7:['x02010','xx0211','020000'],maj7:['x32000','xx0222','xx3210','x02120'],
  sus2:['x02200','xx0230'],sus4:['x02230','xx0233','022200'],add9:['x32033']
};
const movable={
  '':['022100','x02220'],m:['022000','x02210'],'7':['020100','x02020'],
  m7:['020000','x02010'],maj7:['021100','x02120'],dim:['xx0131'],
  dim7:['xx0101'],m7b5:['x0101x'],sus2:['x02200'],sus4:['022200','x02230'],
  '5':['022xxx','x022xx']
};
const shapeAt=(shape,offset=0)=>Array.from(shape,c=>c==='x' ? null : Number(c)+offset);
const shapeBass=shape=>{const index=shape.findIndex(f=>f!==null);return pc(tuning[index]+shape[index]);};
const slashGrips=[
  ['m',4,'322000'],['',0,'032010'],['',7,'x20003'],['',2,'2x0232'],['7',2,'2x0212'],['',0,'332010'],['m',9,'002210']
];

// For less common chords, try a compact grip with contiguous sounding strings.
// A candidate must contain all chord tones, have the specified lowest pitch,
// span at most four frets, and require at most four individually fretted notes.
function findGrip(chord) {
  const formula=patterns.find(([quality])=>quality===chord.suffix);
  if (!formula) return null;
  const tones=new Set(formula[1].map(interval=>pc(chord.root+interval)));
  tones.add(chord.bass);
  if (tones.size>6) return null;
  const target=[...tones].reduce((mask,tone)=>mask | (1<<tone),0);
  for (let start=1;start<=12;start++) {
    let best=null, cost=Infinity;
    const shape=Array(6).fill(null);
    function extend(string,mask,fingers,lastPitch,length) {
      if (mask===target && fingers-length*2<cost) {
        cost=fingers-length*2;best=shape.slice();
      }
      if (string===6) return;
      for (const fret of [0,start,start+1,start+2,start+3]) {
        const pitch=tuning[string]+fret, tone=pc(pitch);
        if (!tones.has(tone) || pitch<lastPitch || (!length && tone!==chord.bass)) continue;
        const used=fingers+Number(fret>0);
        if (used>4) continue;
        shape[string]=fret;
        extend(string+1,mask | (1<<tone),used,pitch,length+1);
        shape[string]=null;
      }
    }
    for (let first=0;first<=6-tones.size;first++) extend(first,0,0,-Infinity,0);
    if (best) return best;
  }
  return null;
}

function fingering(chord) {
  if (!chord || !Number.isInteger(chord.root) || !Number.isInteger(chord.bass)) return null;
  if (chord.bass!==chord.root) {
    for (const [quality,root,frets] of slashGrips) {
      if (quality!==chord.suffix) continue;
      const shape=shapeAt(frets,pc(chord.root-root));
      if (shapeBass(shape)===chord.bass && Math.max(...shape)<=15) return shape;
    }
    return findGrip(chord);
  }
  for (const frets of (Object.hasOwn(openGrips,chord.suffix) ? openGrips[chord.suffix] : [])) {
    const shape=shapeAt(frets);
    if (shapeBass(shape)===chord.root) return shape;
  }
  const forms=Object.hasOwn(movable,chord.suffix) ? movable[chord.suffix] : [];
  const options=forms.map(frets=>shapeAt(frets,pc(chord.root-shapeBass(shapeAt(frets)))));
  options.sort((a,b)=>Math.max(...a)-Math.max(...b));
  return options[0] || findGrip(chord);
}

export function guitarPosition(midi) {
  if (!Number.isInteger(midi)) return 'Микротоновая высота';
  let best=null;
  tuning.forEach((open,index)=>{
    const fret=midi-open;
    if (fret>=0 && fret<=20 && (!best || fret<best.fret)) best={string:6-index,fret};
  });
  if (!best) return 'Вне диапазона стандартной гитары до 20-го лада';
  return best.string+'-я струна, '+(best.fret ? best.fret+'-й лад' : 'открытая');
}


function processMeasure(measure,state,noteItems,guide) {
  const events=new Map(), entries=[], changes=[];
  let cursor=0,previous=null;
  const tick=t=>Math.round(t*1e8);
  for (const node of measure.children) {
    const staff=valueOf(node,'staff') || '1';
    const shift=state.shifts.get(staff) || state.shifts.get('*') || defaultShift;
    const duration=Number(valueOf(node,'duration') || 0)/state.divisions;
    switch (node.localName) {
    case 'attributes':
      state.divisions=Number(valueOf(node,'divisions')) || state.divisions;
      for (const tr of node.querySelectorAll('transpose')) {
        const key=tr.getAttribute('number') || '*';
        if (key==='*') state.shifts.clear();
        state.shifts.set(key,{
          semitones:Number(valueOf(tr,'chromatic') || 0)+12*Number(valueOf(tr,'octave-change') || 0),
          diatonic:inside(tr,'diatonic') ? Number(valueOf(tr,'diatonic')) : null
        });
      }
      break;
    case 'backup': cursor-=duration;previous=null;break;
    case 'forward': cursor+=duration;previous=null;break;
    case 'harmony':
      changes.push({tick:tick(cursor+Number(valueOf(node,'offset') || 0)/state.divisions),
        staff:valueOf(node,'staff') || '*', chord:writtenChord(node,shift)});
      break;
    case 'note': {
      const item=noteItems.get(node);
      const chordMember=!!inside(node,'chord') && previous;
      const grace=!!inside(node,'grace');
      const time=chordMember ? previous.time : cursor;
      // Grace notes have no duration; keep consecutive grace attacks separate.
      const key=chordMember ? previous.key : (grace ? item.id : tick(time));
      previous={time,key};
      if (!chordMember && !grace) cursor+=duration;
      if (node.getAttribute('print-object')==='no') break;
      const p=inside(node,'pitch');
      const pitch=p && pitchOf(valueOf(p,'step'),Number(valueOf(p,'alter') || 0),Number(valueOf(p,'octave')),shift);
      const record={item,staff,pitch,tick:tick(time)};
      entries.push(record);
      if (pitch) {
        if (!events.has(key)) events.set(key,[]);
        events.get(key).push(record);
      }
      break;
    }
    }
  }

  changes.sort((a,b)=>a.tick-b.tick);
  entries.sort((a,b)=>a.tick-b.tick);
  let change=0;
  function advance(until) {
    while (change<changes.length && changes[change].tick<=until) {
      const c=changes[change++];
      if (c.staff==='*') state.harmonies.clear();
      state.harmonies.set(c.staff,c.chord);
    }
  }
  for (const e of entries) {
    advance(e.tick);
    const written=state.harmonies.has(e.staff) ? state.harmonies.get(e.staff) : state.harmonies.get('*');
    guide.byNote.set(e.item.id,{pitch:e.pitch,written});
  }
  advance(Infinity);
  for (const members of events.values()) {
    const pitches=members.map(e=>e.pitch).sort((a,b)=>a.midi-b.midi);
    const chord=inferChord(pitches);
    const names=[...new Set(pitches.map(p=>p.name))];
    const written=guide.byNote.get(members[0].item.id).written;
    const suggested=written || chord;
    const isChord=names.length>1 && suggested && !suggested.silent;
    const anchor=members[0].item.id;
    guide.labels.set(anchor,isChord ? suggested.symbol : names.join(' · '));
    if (isChord) guide.chordLabels.add(anchor);
    for (const e of members) Object.assign(guide.byNote.get(e.item.id),{chord,names});
  }
}

export function guitarGuide(score) {
  const guide={byNote:new Map(),labels:new Map(),chordLabels:new Set()};
  const noteItems=new Map(score.notes.map(item=>[item.node,item]));
  for (const part of score.doc.documentElement.children) {
    if (part.localName!=='part') continue;
    const state={divisions:1,shifts:new Map(),harmonies:new Map()};
    for (const measure of part.children) {
      if (measure.localName==='measure') processMeasure(measure,state,noteItems,guide);
    }
  }
  return guide;
}

export function playingHint(info) {
  if (!info) return null;
  const chord=info.written || info.chord;
  if (!info.pitch && !chord) return null;
  return {
    pitch:info.pitch && info.pitch.name+info.pitch.octave,
    position:info.pitch && guitarPosition(info.pitch.midi),
    chord:chord?.symbol, source:info.written ? 'Аккорд из партитуры' : 'Аккорд по нотам',
    notes:(info.names || []).join(' · '), shape:fingering(chord)
  };
}
