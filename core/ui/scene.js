'use strict';
/* The view outside: a planet's horizon seen from orbit, drawn on the graphics chip.
   Light mode is the day side and dark mode the night side, so switching is a sunrise.
   Panels are real glass to this scene: it knows where they are, bends the view at
   their edges and softens it behind text. Loaded in <head> so the first paint
   already has the right colours. */
const Scene = (() => {
  const root = document.documentElement;
  const sysDark = matchMedia('(prefers-color-scheme:dark)'), calm = matchMedia('(prefers-reduced-motion:reduce)');
  const [savedTheme, savedStill] = (/(?:^|; )look=([^;]*)/.exec(document.cookie)?.[1] || '').split('.');
  let pref = savedTheme || '', still = savedStill === 'true', tired = false, dark;
  const resolve = () => pref ? pref === 'dark' : sysDark.matches;
  const moving = () => !still && !tired && !calm.matches;

  const VERT = 'attribute vec2 a;void main(){gl_Position=vec4(a,0.,1.);}';
  const FRAG = `
precision highp float;
uniform vec2 u_res;      // css pixels
uniform float u_scale;   // canvas pixels per css pixel
uniform float u_time, u_day, u_warp, u_flow, u_flowA;
uniform vec3 u_geo;      // planet centre x, y and radius
uniform float u_sun;     // angle of the sun along the horizon
uniform vec4 u_rect[6];
uniform vec3 u_glass[6]; // corner radius, frost, opacity
float hash(vec2 p){p=fract(p*vec2(123.34,456.21));p+=dot(p,p+45.32);return fract(p.x*p.y);}
float noise(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);
  return mix(mix(hash(i),hash(i+vec2(1,0)),f.x),mix(hash(i+vec2(0,1)),hash(i+vec2(1,1)),f.x),f.y);}
float fbm(vec2 p){return noise(p)*.55+noise(p*2.1+7.3)*.28+noise(p*4.3+1.7)*.17;}
float stars(vec2 p,float cell,float keep,float size){
  vec2 g=p/cell,i=floor(g),f=fract(g)-.5;float h=hash(i);
  if(h>keep)return 0.;
  vec2 o=(vec2(hash(i+3.1),hash(i+9.7))-.5)*.7;
  float tw=.72+.28*sin(u_time*(.5+h*40.)+h*600.);
  return smoothstep(size,0.,length(f-o)*cell)*tw*(.35+.65*hash(i+5.5));}
float lamps(vec2 g,vec2 n,float keep){vec2 q=g*n,i=floor(q),f=fract(q)-.5;if(hash(i+21.)>keep)return 0.;
  vec2 o=(vec2(hash(i+1.3),hash(i+8.2))-.5)*.5;return exp(-dot(f-o,f-o)*26.)*(.3+.7*hash(i+4.));}
vec3 scene(vec2 p,float soft){
  float k=min(u_res.x,u_res.y);
  vec2 v=p-u_geo.xy;float r=length(v),h=(r-u_geo.z)/k,ang=atan(v.x,-v.y);
  float arc=(ang-u_sun)*u_geo.z/k;
  vec2 sp=u_geo.xy+u_geo.z*vec2(sin(u_sun),-cos(u_sun));
  float sd=length(p-sp)/k;
  float near=exp(-arc*arc*2.6),up=max(h,0.),dn=max(-h,0.);
  float edge=smoothstep(-.0025-.02*soft,.0025+.02*soft,h);
  // the surface turns slowly and crowds together towards the horizon
  vec2 g=vec2(v.x/k*1.5+u_time*.006,dn*1.5+1.15*(1.-exp(-dn*4.)));

  // night side
  float dust=fbm(p/k*1.7+vec2(u_time*.002,3.))*fbm(p/k*3.1+9.);
  vec3 sky=mix(vec3(.010,.014,.027),vec3(.016,.034,.072),exp(-up*1.5))+vec3(.042,.054,.088)*dust*(1.-.4*soft);
  vec2 q=(p-.5*u_res)*(1.-u_warp*.06)+.5*u_res;
  float s=1.1*stars(q,31.,.30,1.25)+1.25*stars(q+91.,79.,.42,1.9)+.6*stars(q+40.,17.,.24,.95);
  sky+=vec3(.86,.92,1.)*s*(1.-.74*soft)*smoothstep(0.,.16,h);
  vec3 air=mix(vec3(.16,.46,.92),vec3(1.,.50,.22),near);
  float lit=.42+1.0*near;vec3 blue=vec3(.10,.34,.78);
  sky+=air*lit*(exp(-up/.011)*.9*(1.-.4*soft)+exp(-up/.045)*.30)+blue*(exp(-up/.09)*.30+exp(-up/.30)*.10);
  float land=smoothstep(.46,.62,fbm(g*1.3+4.));
  float web=smoothstep(.40,.74,noise(g*5.1+2.))*land;
  float town=(lamps(g,vec2(95.,80.),web*.40)+.7*lamps(g+5.,vec2(160.,130.),web*.46))*land+web*web*.05;
  vec3 gnd=vec3(.007,.011,.020)+vec3(.012,.018,.030)*fbm(g*2.3)+vec3(1.,.70,.40)*town*(1.05-.62*soft)*smoothstep(0.,.05,dn)*(1.-.7*near);
  gnd+=air*lit*exp(-dn/.012)*.50+mix(blue,air,near*.6)*exp(-dn/.085)*.20;
  vec3 night=mix(gnd,sky,edge);
  night+=vec3(1.,.72,.46)*(exp(-sd*sd*900.)*1.3*edge+exp(-sd*9.)*.40+exp(-sd*4.)*.05);
  // files crossing: a light runs along the horizon
  float fa=(ang-u_flow)*u_geo.z/k;
  vec3 comet=vec3(1.,.62,.42)*u_flowA*exp(-abs(h)/.010)*exp(-fa*fa*160.);
  night+=comet*1.6;

  // day side
  vec3 dsky=mix(vec3(.20,.41,.72),vec3(.60,.79,.94),exp(-up/.30));dsky=mix(dsky,vec3(.97,.985,.99),exp(-up/.085));
  dsky+=s*.5*smoothstep(.22,.55,h)*(1.-soft);
  dsky=mix(dsky,vec3(1.),.16*smoothstep(.45,.8,fbm(vec2(p.x/k*1.1+u_time*.004,p.y/k*3.6)))*exp(-up/.2));
  float cl=fbm(g*vec2(1.5,1.9)+vec2(0.,2.)),cl2=fbm(g*vec2(4.,3.1)+cl*1.4);
  vec3 dg=mix(vec3(.33,.58,.82),vec3(.975,.985,.99),smoothstep(.36,.62,cl*.6+cl2*.4));
  dg=mix(dg,vec3(.985,.992,.995),exp(-dn/.045)*.8);
  vec3 day=mix(dg,dsky,edge);
  day+=vec3(.55,.34,.16)*exp(-sd*4.5)*.34+vec3(1.,.96,.9)*(exp(-sd*sd*700.)*.6*edge+exp(-abs(h)/.006)*.22*(1.-soft));
  day-=vec3(0.,.28,.38)*min(1.,dot(comet,vec3(.6)));

  // sunrise spreads outwards from the sun
  float d=smoothstep(0.,1.,clamp(u_day*2.6-sd*.9,0.,1.));
  vec3 dawn=vec3(1.,.55,.30)*d*(1.-d)*.55*exp(-abs(h)*3.);
  return mix(night,day,d)+dawn;
}
float box(vec2 p,vec2 b,float r,out vec2 n){vec2 q=abs(p)-b+r,s=sign(p);
  if(max(q.x,q.y)<0.)n=q.x>q.y?vec2(s.x,0.):vec2(0.,s.y);else{vec2 m=max(q,0.);n=s*m/max(length(m),.001);}
  return length(max(q,0.))+min(max(q.x,q.y),0.)-r;}
void main(){
  vec2 p=vec2(gl_FragCoord.x,u_res.y*u_scale-gl_FragCoord.y)/u_scale;
  vec3 col=vec3(0.);float shade=0.,inside=-1.;vec2 n=vec2(0.);float depth=0.;vec3 gl=vec3(0.);
  for(int i=0;i<6;i++){
    if(u_rect[i].z<1.)continue;
    vec2 m;float d=box(p-u_rect[i].xy-.5*u_rect[i].zw,.5*u_rect[i].zw,min(u_glass[i].x,.5*min(u_rect[i].z,u_rect[i].w)),m);
    if(d<0.){inside=1.;n=m;depth=-d;gl=u_glass[i];}
    else shade=max(shade,exp(-d/9.)*u_glass[i].z);
  }
  if(inside<0.){col=scene(p,0.);col*=1.-shade*mix(.35,.10,u_day);}
  else{
    float a=gl.z,t=clamp(depth/20.,0.,1.),bend=(1.-t)*(1.-t);
    vec2 o=-n*bend*46.*a;float soft=gl.y*a;
    if(t<1.){ // colours part slightly where the glass curves
      vec2 c=n*bend*2.5*a;col=vec3(scene(p+o-c,soft).r,scene(p+o,soft).g,scene(p+o+c,soft).b);
    }else col=scene(p,soft);
    // keep what lies behind text quiet, so words stay readable over any view
    float l=dot(col,vec3(.3,.6,.1));
    vec3 q=mix(col*mix(.95,.62/(1.+1.6*l),soft),mix(col,vec3(.945,.962,.976),soft*(.42+.34*soft)),u_day);
    col=mix(col,q,a);
    vec2 sp=u_geo.xy+u_geo.z*vec2(sin(u_sun),-cos(u_sun));
    vec2 L=normalize(mix(vec2(-.55,-.83),normalize(sp-p),.35));
    float k=dot(n,L),rim=pow(max(k,0.),2.)+.55*pow(max(-k,0.),3.);
    col+=a*rim*(smoothstep(2.2,.2,depth)*mix(.34,.5,u_day)+exp(-depth/5.)*mix(.07,.16,u_day));
  }
  col+=(hash(p+fract(u_time))-.5)/255.;
  gl_FragColor=vec4(col,1.);
}`;

  let cv, gl, U = {}, ok = false;
  let W = 0, H = 0, quality = 1, locked = false;
  let time = 40, day = 0, warp = 0, flow = null, flowA = 0, flowPos = -1;
  let raf = 0, prev = 0, lastDraw = 0, awake = 0, watch = 0, slow = 0, frames = 0;
  const frost = new Map();

  function init() {
    if (window.Android?.plain?.()) return fallback();
    cv = document.createElement('canvas'); cv.id = 'space'; cv.setAttribute('aria-hidden', 'true');
    document.body.prepend(cv);
    gl = cv.getContext('webgl', {alpha: false, antialias: false, depth: false, stencil: false, powerPreference: 'low-power'});
    cv.addEventListener('webglcontextlost', e => { e.preventDefault(); ok = false; fallback(); });
    cv.addEventListener('webglcontextrestored', () => { if (build()) { root.classList.remove('flat'); wake(); } });
    if (!gl || !build()) return fallback();
    new ResizeObserver(() => { stir(700); }).observe(document.body);
  }
  const fallback = () => root.classList.add('flat'); // plain CSS sky and plain panels
  function build() {
    const sh = (t, s) => { const x = gl.createShader(t); gl.shaderSource(x, s); gl.compileShader(x); return x; };
    const p = gl.createProgram();
    gl.attachShader(p, sh(gl.VERTEX_SHADER, VERT)); gl.attachShader(p, sh(gl.FRAGMENT_SHADER, FRAG)); gl.linkProgram(p);
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) { if (!gl.isContextLost()) console.warn('scene:', gl.getProgramInfoLog(p)); return false; }
    gl.useProgram(p);
    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    const a = gl.getAttribLocation(p, 'a'); gl.enableVertexAttribArray(a); gl.vertexAttribPointer(a, 2, gl.FLOAT, false, 0, 0);
    U = {}; for (const n of ['res', 'scale', 'time', 'day', 'warp', 'flow', 'flowA', 'geo', 'sun', 'rect', 'glass']) U[n] = gl.getUniformLocation(p, 'u_' + n);
    return ok = true;
  }

  function draw(dt) {
    W = innerWidth; H = innerHeight;
    const s = Math.min(devicePixelRatio || 1, 2) * quality, w = Math.round(W * s), h = Math.round(H * s);
    if (cv.width !== w || cv.height !== h) { cv.width = w; cv.height = h; gl.viewport(0, 0, w, h); }
    const tall = H > W, R = tall ? H * 1.05 : W * 1.15;
    const geo = tall ? [W * .30, H * .135 + R, R] : [W * .40, H * .40 + R, R];
    const rects = new Float32Array(24), glass = new Float32Array(18); let i = 0;
    const bare = W <= 640; // the phone header is open sky
    for (const el of document.querySelectorAll('[data-glass]')) {
      if (i > 5) break;
      if (bare && (el.id === 'addr' || el.id === 'find')) continue;
      const b = el.getBoundingClientRect(); if (!b.width || !b.height) continue;
      const goal = +el.dataset.glass, f = frost.get(el) ?? goal, n = f + (goal - f) * Math.min(1, dt * 7);
      frost.set(el, Math.abs(goal - n) < .004 ? goal : n); if (n !== goal) awake = Math.max(awake, performance.now() + 120);
      rects.set([b.left, b.top, b.width, b.height], i * 4);
      glass.set([parseFloat(getComputedStyle(el).borderTopLeftRadius) || 0, n, +getComputedStyle(el).opacity], i * 3); i++;
    }
    const sun = tall ? .30 : .36;
    gl.uniform2f(U.res, W, H); gl.uniform1f(U.scale, w / W); gl.uniform1f(U.time, time); gl.uniform1f(U.day, day); gl.uniform1f(U.warp, warp);
    gl.uniform3fv(U.geo, geo); gl.uniform1f(U.sun, sun);
    const reach = Math.min(1.2, W / R * .62);
    gl.uniform1f(U.flow, flowPos * reach); gl.uniform1f(U.flowA, flowA);
    gl.uniform4fv(U.rect, rects); gl.uniform3fv(U.glass, glass);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  }

  /* Full speed while something moves, 30 frames a second while you are using the
     app, and nothing at all once it has been left alone for a while. */
  function tick(now) {
    raf = 0;
    if (!ok || document.hidden) { prev = 0; return; }
    const dt = prev ? Math.min(.1, (now - prev) / 1000) : .016, busy = now < awake || flow || flowA > .01;
    const goal = dark ? 0 : 1, sunUp = Math.abs(goal - day) > .001;
    if (!busy && !sunUp && now - lastDraw < 31) return void (raf = requestAnimationFrame(tick));
    if (prev && !locked && (busy || sunUp)) judge(now - prev);
    prev = now; lastDraw = now;
    if (moving()) time += dt;
    day = sunUp && moving() ? day + Math.sign(goal - day) * Math.min(Math.abs(goal - day), dt / 1.15) : goal;
    warp += (0 - warp) * Math.min(1, dt * 5);
    flowA += ((flow ? 1 : 0) - flowA) * Math.min(1, dt * 4);
    if (flow || flowA > .01) { flowPos += dt * .55 * (flow || 1); if (flowPos > 1.1) flowPos = -1.1; if (flowPos < -1.1) flowPos = 1.1; }
    draw(dt);
    if (moving() ? now < watch || flow || sunUp : now < awake) raf = requestAnimationFrame(tick); else prev = 0;
  }
  function judge(ms) { // a weak graphics chip gets a smaller picture, then a still one
    if (performance.now() < 3000) return; // opening the page is not a fair test
    frames++; slow += ms;
    if (frames < 40 && !(slow > 1200 && frames >= 5)) return;
    const mean = slow / frames; frames = slow = 0;
    if (mean < 30) return;
    if (quality > .3) quality *= mean > 80 ? .5 : .7; else tired = true;
  }
  function wake() { if (ok && !raf && !document.hidden) raf = requestAnimationFrame(tick); }
  function stir(ms = 400) { const n = performance.now(); awake = Math.max(awake, n + ms); watch = Math.max(watch, n + 40000); wake(); }

  function apply(animate) {
    root.classList.toggle('still', still);
    const was = dark; dark = resolve();
    const set = () => { root.dataset.theme = dark ? 'dark' : 'light'; };
    if (was === undefined || was === dark) set();
    else if (animate && moving() && document.startViewTransition && !document.hidden) {
      const t = document.startViewTransition(set); t.ready.catch(() => {}); t.finished.catch(() => {}); // a newer switch may cut this one short
    }
    else set();
    if (was === undefined) day = dark ? 0 : 1;
    if (was !== dark) { frame(); if (was !== undefined) stir(1500); }
  }
  function frame() { // the window or status bar around the page follows along
    if (window.Android?.look) return window.Android.look(dark);
    fetch('/api/frame', {method: 'POST', body: JSON.stringify({dark})}).catch(() => {});
  }

  apply(false);
  sysDark.addEventListener('change', () => apply(true));
  calm.addEventListener('change', () => stir());
  document.addEventListener('DOMContentLoaded', () => { init(); stir(900); });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) stir(); });
  for (const t of ['pointermove', 'pointerdown', 'keydown', 'wheel', 'touchmove']) addEventListener(t, () => { watch = performance.now() + 40000; wake(); }, {passive: true});

  return {
    get dark() { return dark; }, get pref() { return pref; }, get still() { return still; }, get moving() { return moving(); },
    set(p, s) { // from saved settings
      if (p === pref && s === still) return;
      pref = p; still = s; document.cookie = `look=${pref}.${still}; path=/; samesite=strict`;
      apply(true); stir();
    },
    stir,
    nudge(dir) { if (moving()) { warp = dir * 1; } stir(900); },
    flow(d) { if (!!d !== !!flow) { flowPos = d < 0 ? 1.1 : -1.1; } flow = d || null; if (d) wake(); },
    hold(q) { quality = q; locked = true; stir(); }, // used by tests to keep full quality
  };
})();
