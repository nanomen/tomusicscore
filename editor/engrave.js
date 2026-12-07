import createModule from './vendor/verovio-module.mjs';
import {VerovioToolkit} from './vendor/verovio.mjs';
import './vendor/Midi.js';

const moduleReady = createModule();
let toolkit;
const options = {
  inputFrom:'xml', pageWidth:2000, pageHeight:2450, scale:45, adjustPageHeight:true,
  svgViewBox:true, breaks:'auto', header:'none', footer:'none'
};

function pageData(engine,requested,focus) {
  const total = engine.getPageCount();
  if (!total) throw Error('Не удалось разложить партитуру по страницам.');
  const page = Math.min(total,Math.max(1,(focus && engine.getPageWithElement(focus)) || requested || 1));
  return {page,total,svg:engine.renderToSVG(page)};
}

self.onmessage = async ({data:{request,action,xml,page,focus}}) => {
  try {
    const wasm = await moduleReady;
    let result;
    if (action==='load') {
      const candidate = new VerovioToolkit(wasm);
      try {
        candidate.setOptions(options);
        if (!candidate.loadData(xml)) throw Error('Verovio не смог прочитать эту запись MusicXML.');
        result = pageData(candidate,page,focus);
      } catch (error) { candidate.destroy(); throw error; }
      toolkit?.destroy();
      toolkit = candidate;
    } else if (action==='page') {
      result = pageData(toolkit,page,focus);
    } else if (action==='audio') {
      const encoded=toolkit.renderToMIDI();
      const midi=new self.Midi(Uint8Array.from(atob(encoded), c=>c.charCodeAt(0)));
      const notes=midi.tracks.flatMap(track=>track.notes.map(n=>({
        start:n.time, duration:n.duration, pitch:n.midi, velocity:n.velocity
      }))).sort((a,b)=>a.start-b.start);
      if (!notes.length) throw Error('В этой партитуре нет звучащих нот.');
      result={notes,duration:midi.duration,events:toolkit.renderToTimemap()};
    } else throw Error('Неизвестная операция.');
    self.postMessage({request,result});
  } catch (error) {
    self.postMessage({request,error:error?.message || 'Ошибка нотного движка.'});
  }
};
