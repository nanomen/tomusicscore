// Schedule short look-ahead windows so Stop and seeking also work on long scores.
export class Player {
  constructor(onFrame) {
    this.onFrame=onFrame;
    this.voices=new Set();
    this.position=0;
    this.active=new Set();
    this.playing=false;
  }
  async unlock() {
    if (!this.context) {
      const Context=window.AudioContext || window.webkitAudioContext;
      if (!Context) throw Error('Браузер не поддерживает Web Audio.');
      this.context=new Context();
      this.output=this.context.createDynamicsCompressor();
      this.output.connect(this.context.destination);
    }
    await this.context.resume();
  }
  setScore(data) {
    this.stop();
    this.data=data;
    this.notify();
  }
  notify() {
    this.onFrame(this.position,this.data?.duration || 0,this.playing,this.active);
  }
  start() {
    if (!this.data || this.playing) return;
    if (this.position>=this.data.duration) this.position=0;
    this.origin=this.context.currentTime-this.position;
    this.cursor=0;
    this.event=0;
    this.active.clear();
    this.playing=true;
    this.tick();
    if (this.playing) this.timer=setInterval(()=>this.tick(),35);
  }
  tick() {
    this.position=Math.max(0,this.context.currentTime-this.origin);
    if (this.position>=this.data.duration) {
      this.position=this.data.duration;
      this.pause();
      return;
    }
    const {notes,events}=this.data;
    while (this.cursor<notes.length && notes[this.cursor].start<this.position+0.16) {
      const note=notes[this.cursor++];
      const end=this.origin+note.start+note.duration;
      if (end>this.context.currentTime+0.002) this.voice(note,Math.max(this.context.currentTime,this.origin+note.start),end);
    }
    while (this.event<events.length && events[this.event].tstamp<=this.position*1000) {
      const event=events[this.event++];
      for (const id of event.off || []) this.active.delete(id);
      for (const id of event.on || []) this.active.add(id);
    }
    this.notify();
  }
  voice(note,start,end) {
    const osc=this.context.createOscillator(), gain=this.context.createGain();
    osc.type='triangle';
    osc.frequency.value=440*Math.pow(2,(note.pitch-69)/12);
    const peak=Math.max(0.003,Math.min(1,note.velocity)*0.20);
    const attack=Math.min(end,start+0.012);
    gain.gain.setValueAtTime(0.0001,start);
    gain.gain.exponentialRampToValueAtTime(peak,attack);
    gain.gain.exponentialRampToValueAtTime(Math.max(0.001,peak*0.38),end);
    gain.gain.exponentialRampToValueAtTime(0.0001,end+0.03);
    osc.connect(gain); gain.connect(this.output);
    this.voices.add(osc);
    osc.onended=()=>{this.voices.delete(osc); osc.disconnect(); gain.disconnect();};
    osc.start(start); osc.stop(end+0.035);
  }
  pause() {
    if (this.playing) this.position=Math.min(this.data.duration,this.context.currentTime-this.origin);
    clearInterval(this.timer);
    this.playing=false;
    for (const osc of this.voices) {osc.disconnect(); osc.stop();}
    this.voices.clear();
    this.active.clear();
    this.notify();
  }
  stop() {this.pause(); this.position=0; this.notify();}
  seek(value) {
    const resume=this.playing;
    this.pause();
    this.position=Math.min(this.data?.duration || 0,Math.max(0,value));
    if (resume && this.position<this.data.duration) this.start(); else this.notify();
  }
}
