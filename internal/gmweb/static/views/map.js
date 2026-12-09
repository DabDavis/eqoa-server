// The world map: every NPC of a world as the running world has it, the players
// online, and (with the game disc loaded, views/disc.js) the terrain under
// them. Pan with a drag, zoom with the wheel or a pinch, click a marker for
// what it is. An NPC's Path… opens the path editor (views/paths.js);
// #/map/<world>/<npc>/path opens it from the NPC's page. Two layers more, each
// a toggle kept in this browser (map_layers, ops_maplayers.go): the XP camps
// of #tele (an XP badge; hover for its levels and EQOA-Data's note, click for
// its loot tables and a teleport) and the coach stops (a horseshoe, as the
// stables' signs carry; hover for the town, click for its routes; the live
// game's routes drawn as lines under every marker); the quest givers
// (map_quests: a "!", gold for one with a quest in the game, grey for drafts
// only; click for its quests and where they send players); and the town
// names, over everything, the same size at every zoom. And the community's
// map marks (ops_mapmarks.go): those on every map (map_marks, a teal flag) and
// the places players suggest for them (map_suggestions, an orange flag; click
// to accept or dismiss). #/map/<world>/@<x>,<z> opens centred on a place.

import { h, mount, pageHead, button, toast, store, debounce, formBox } from '../lib/dom.js';
import { op } from '../lib/api.js';
import { describe } from '../lib/meta.js';
import { go } from '../lib/nav.js';
import { discTerrain, stableHorseshoe } from './disc.js';
import { PathEditor } from './paths.js';


const CELL = 2000;

export async function render(box, [worldSeg, focusSeg, modeSeg]) {
  const meta = await describe('npcs');
  const worlds = (meta.enums.world || []).slice(0, 10);
  let world = worldSeg !== undefined ? Number(worldSeg) : Number(store('map.world') || 0);
  // a place to centre on (@x,z: Map suggestions' "On the World map") or an NPC
  const at = typeof focusSeg === 'string' && focusSeg.startsWith('@') ? focusSeg.slice(1).split(',').map(Number) : null;
  const focus = focusSeg !== undefined && !at ? Number(focusSeg) : null;

  const worldSel = h('select', { 'aria-label': 'World' }, ...worlds.map((w) => h('option', { value: w.value, selected: w.value === world }, `${w.label} (${w.value})`)));
  const find = h('input', { type: 'search', placeholder: 'find an NPC or player', 'aria-label': 'Find' });
  const showNPC = h('input', { type: 'checkbox', checked: true });
  const showPlayers = h('input', { type: 'checkbox', checked: true });
  const showTerrain = h('input', { type: 'checkbox', checked: true });
  const showCamps = h('input', { type: 'checkbox', checked: store('map.camps') !== '0', 'aria-label': 'XP camps' });
  const showCoaches = h('input', { type: 'checkbox', checked: store('map.coaches') !== '0', 'aria-label': 'Coaches' });
  const showQuests = h('input', { type: 'checkbox', checked: store('map.quests') !== '0', 'aria-label': 'Quest givers' });
  const showTowns = h('input', { type: 'checkbox', checked: store('map.towns') !== '0', 'aria-label': 'Town names' });
  const showMarks = h('input', { type: 'checkbox', checked: store('map.cmarks') !== '0', 'aria-label': 'Community marks' });
  const showSuggested = h('input', { type: 'checkbox', checked: store('map.csugg') !== '0', 'aria-label': 'Suggested marks' });
  const canvas = h('canvas', { 'aria-label': 'World map' });
  const tip = h('div', { class: 'map-tip hidden' });
  const info = h('div', { class: 'map-info hidden' });
  const status = h('span', { class: 'badge' }, '…');
  const legend = h('div', { class: 'map-legend' });
  const wrap = h('div', { class: 'map-wrap' }, canvas, legend,
    h('div', { class: 'map-hud' }, worldSel, find,
      h('label', { class: 'check badge' }, showNPC, 'NPCs'), h('label', { class: 'check badge' }, showPlayers, 'players'),
      h('label', { class: 'check badge' }, showTerrain, 'terrain'),
      h('label', { class: 'check badge', title: "EQOA-Data's XP camps: #tele's, and its map's other camps (paler, not #tele's)" }, showCamps, 'XP camps'),
      h('label', { class: 'check badge', title: 'Every coachman: its town and routes' }, showCoaches, 'coaches'),
      h('label', { class: 'check badge', title: 'Every NPC that gives a quest: gold with one in the game, grey with drafts only' }, showQuests, 'quest givers'),
      h('label', { class: 'check badge', title: "The towns' names, by EQOA-Data's map" }, showTowns, 'towns'),
      h('label', { class: 'check badge', title: 'The marks every vanilla map shows (Map suggestions accepted, or a GM\'s own)' }, showMarks, 'community marks'),
      h('label', { class: 'check badge', title: 'The places players suggest for every map, waiting for a GM' }, showSuggested, 'suggested marks'), status),
    tip, info);
  mount(box, pageHead('World map', 'NPCs as they stand and players online, over the terrain off your game disc: load it once on the Game disc page and this computer keeps the map.'), wrap);

  queueMicrotask(() => mount(legend, ...KINDS.map(([label, colour]) => {
    const dot = h('i');
    dot.style.background = colour;
    return h('span', null, dot, label);
  }), h('span', null, h('strong', null, '▲'), ' player'),
    h('span', null, legendIcon((c) => drawXP(c, 13, 9, 1, false)), 'XP camp'),
    h('span', null, coachLegend, 'coach'),
    h('span', null, legendIcon((c) => drawQuest(c, 13, 9, 1, false, true)), 'quest giver'),
    h('span', null, legendIcon((c) => drawFlag(c, 13, 9, 1, false, false)), 'community mark'),
    h('span', null, legendIcon((c) => drawFlag(c, 13, 9, 1, false, true)), 'suggested mark')));
  const coachLegend = legendIcon((c) => drawHorseshoe(c, 13, 9, 1, false));
  stableHorseshoe().then((img) => {
    if (!img) return;
    shoe = img;
    const c = coachLegend.getContext('2d');
    c.clearRect(0, 0, coachLegend.width, coachLegend.height);
    drawCoach(c, 13, 9, 1, false, shoe);
    draw();
  });
  const ctx = canvas.getContext('2d');
  let npcs = [], names = [], players = [];
  let camps = [], coaches = [], towns = [], you = null; // map_layers
  let givers = []; // map_quests
  let cmarks = [], csugg = [], kinds = []; // map_marks, map_suggestions (waiting)
  let shoe = null; // the stables' horseshoe off the disc (disc.js), once it is read
  let view = { cx: 0, cz: 0, scale: 0.05 }; // world units -> pixels
  let selected = null, moving = null, hover = null;
  let terrain = null; // {tiles:[{x0,z0,x1,z1,img}], cancel}
  let paths = null; // the path editor (views/paths.js)
  let dpr = Math.min(2, window.devicePixelRatio || 1);

  const resize = () => {
    dpr = Math.min(2, window.devicePixelRatio || 1);
    const r = wrap.getBoundingClientRect();
    canvas.width = Math.max(1, Math.round(r.width * dpr));
    canvas.height = Math.max(1, Math.round(r.height * dpr));
    draw();
  };
  const ro = new ResizeObserver(resize);
  ro.observe(wrap);

  const toScreen = (x, z) => [(x - view.cx) * view.scale * dpr + canvas.width / 2, (z - view.cz) * view.scale * dpr + canvas.height / 2];
  const toWorld = (sx, sy) => [(sx * dpr - canvas.width / 2) / (view.scale * dpr) + view.cx, (sy * dpr - canvas.height / 2) / (view.scale * dpr) + view.cz];
  paths = new PathEditor({
    wrap, ctx, toScreen, toWorld, dpr: () => dpr, redraw: () => draw(), world: () => world,
    // a path's ground: at least 3 pixels a unit round a creature with none
    fit: (x0, z0, x1, z1) => {
      const r = wrap.getBoundingClientRect();
      view.cx = (x0 + x1) / 2;
      view.cz = (z0 + z1) / 2;
      view.scale = Math.max(0.3, Math.min(6, 0.6 * Math.min(r.width / Math.max(1, x1 - x0), r.height / Math.max(1, z1 - z0)), 3));
      draw();
    },
  });

  // what a marker's colour says (the legend draws the same table)
  const KINDS = [
    ['dead', '#5a6070'], ['GM spawn', '#c084fc'], ['merchant', '#f0c36a'], ['banker / smith', '#7cc4ff'],
    ['friendly', '#8fd19e'], ['attackable', '#ff7a6b'],
  ];
  function kindOf(n) {
    const [, , , , type, flags] = n;
    if (flags & 1) return 0;
    if (flags & 2) return 1;
    if (type & 1) return 2;
    if (type & 0x0a) return 3;
    if (type & 0x80) return 4;
    return 5;
  }
  const colourOf = (n) => KINDS[kindOf(n)][1];

  // a name under a marker, outlined so it reads over the terrain
  function label(text, sx, sy, colour) {
    ctx.font = `600 ${11 * dpr}px system-ui, sans-serif`;
    ctx.textAlign = 'center';
    ctx.lineWidth = 3 * dpr;
    ctx.strokeStyle = 'rgba(0,0,0,0.85)';
    ctx.strokeText(text, sx, sy);
    ctx.fillStyle = colour;
    ctx.fillText(text, sx, sy);
    ctx.textAlign = 'start';
    ctx.font = `${11 * dpr}px system-ui, sans-serif`;
  }

  function draw() {
    const W = canvas.width, H = canvas.height;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.fillStyle = '#0a0c10';
    ctx.fillRect(0, 0, W, H);
    // terrain
    if (terrain && showTerrain.checked) {
      ctx.imageSmoothingEnabled = view.scale < 0.2;
      for (const t of terrain.tiles) {
        const [x0, y0] = toScreen(t.x0, t.z0);
        const [x1, y1] = toScreen(t.x1, t.z1);
        if (x1 < 0 || y1 < 0 || x0 > W || y0 > H) continue;
        ctx.drawImage(t.img, x0, y0, x1 - x0, y1 - y0);
      }
    }
    // the zone grid
    const [wx0, wz0] = toWorld(0, 0);
    const [wx1, wz1] = toWorld(W / dpr, H / dpr);
    ctx.strokeStyle = 'rgba(255,255,255,0.07)';
    ctx.lineWidth = 1;
    ctx.font = `${11 * dpr}px system-ui, sans-serif`;
    ctx.fillStyle = 'rgba(255,255,255,0.25)';
    // a label every few lines, so they never run into each other
    const every = Math.max(1, Math.ceil(70 / (CELL * view.scale)));
    for (let gx = Math.floor(wx0 / CELL) * CELL; gx <= wx1; gx += CELL) {
      const [sx] = toScreen(gx, 0);
      ctx.beginPath(); ctx.moveTo(sx, 0); ctx.lineTo(sx, H); ctx.stroke();
      if (Math.round(gx / CELL) % every === 0) ctx.fillText(String(gx), sx + 3 * dpr, H - 6 * dpr);
    }
    for (let gz = Math.floor(wz0 / CELL) * CELL; gz <= wz1; gz += CELL) {
      const [, sy] = toScreen(0, gz);
      ctx.beginPath(); ctx.moveTo(0, sy); ctx.lineTo(W, sy); ctx.stroke();
      if (Math.round(gz / CELL) % every === 0) ctx.fillText(String(gz), W - 50 * dpr, sy - 3 * dpr);
    }
    // the coach routes under every marker: the live game's network (EQOA-Data's
    // coach map, each pair once) from coachman to coachman; the selected or
    // hovered coach's own brighter
    ctx.globalAlpha = paths?.editing ? 0.35 : 1;
    if (showCoaches.checked) {
      const own = selected?.kind === 'coach' ? selected.c : hover?.kind === 'coach' ? hover.c : null;
      for (const lit of [false, true]) {
        for (const [a, b] of coachRoutes()) {
          if (lit !== Boolean(own && (a === own || b === own))) continue;
          const [ax, ay] = toScreen(a.x, a.z);
          const [bx, by] = toScreen(b.x, b.z);
          ctx.strokeStyle = lit ? 'rgba(255,214,140,0.95)' : 'rgba(236,206,160,0.55)';
          ctx.lineWidth = (lit ? 3 : 1.5) * dpr;
          ctx.setLineDash(lit ? [] : [6 * dpr, 4 * dpr]);
          ctx.beginPath(); ctx.moveTo(ax, ay); ctx.lineTo(bx, by); ctx.stroke();
        }
      }
      ctx.setLineDash([]);
    }
    ctx.globalAlpha = 1;
    // NPCs
    // small and see-through when far out, where thousands overlap the terrain
    const r = Math.max(1.1, Math.min(5, view.scale * 40)) * dpr;
    // dimmed while a path is edited over them
    ctx.globalAlpha = paths?.editing ? 0.35 : view.scale < 0.08 ? 0.7 : 1;
    const q = find.value.trim().toLowerCase();
    if (showNPC.checked) {
      for (const n of npcs) {
        const [sx, sy] = toScreen(n[1], n[2]);
        if (sx < -10 || sy < -10 || sx > W + 10 || sy > H + 10) continue;
        const hit = q && names[n[6]].toLowerCase().includes(q);
        ctx.fillStyle = hit ? '#ffffff' : colourOf(n);
        ctx.beginPath();
        ctx.arc(sx, sy, hit ? r * 1.8 : r, 0, Math.PI * 2);
        ctx.fill();
        if (view.scale > 0.6) {
          ctx.fillStyle = 'rgba(231,233,239,0.85)';
          ctx.fillText(names[n[6]], sx + r + 3 * dpr, sy + 4 * dpr);
        }
      }
    }
    ctx.globalAlpha = 1;
    // the coaches and the XP camps, the same size at every zoom
    ctx.globalAlpha = paths?.editing ? 0.35 : 1;
    if (showCoaches.checked) {
      for (const c of coaches) {
        const [sx, sy] = toScreen(c.x, c.z);
        if (sx < -20 || sy < -20 || sx > W + 20 || sy > H + 20) continue;
        drawCoach(ctx, sx, sy, dpr, hover?.kind === 'coach' && hover.c === c, shoe);
        // a coach's town is named by the towns' layer when it is on
        if (view.scale > 0.15 && !(showTowns.checked && c.named)) label(c.town, sx, sy + 16 * dpr, '#e8d2b0');
      }
    }
    if (showQuests.checked) {
      for (const g of givers) {
        const [sx, sy] = toScreen(g.x, g.z);
        if (sx < -20 || sy < -20 || sx > W + 20 || sy > H + 20) continue;
        drawQuest(ctx, sx, sy, dpr, hover?.kind === 'giver' && hover.c === g, g.status === 'in the game');
      }
    }
    if (showCamps.checked) {
      // the map's other camps first, the #tele camps over them
      for (const c of [...camps.filter((c) => !c.tele), ...camps.filter((c) => c.tele)]) {
        const [sx, sy] = toScreen(c.x, c.z);
        if (sx < -30 || sy < -20 || sx > W + 30 || sy > H + 20) continue;
        drawXP(ctx, sx, sy, dpr, hover?.kind === 'camp' && hover.c === c, !c.tele);
        if (view.scale > 0.08) label((c.tele ? c.key : c.name) + (c.levels ? ' ' + c.levels : ''), sx, sy + 17 * dpr, c.tele ? '#ffe08a' : '#e8dcb8');
      }
    }
    // the community's marks, and the places suggested for them
    if (showMarks.checked) {
      for (const m of cmarks) {
        const [sx, sy] = toScreen(m.x, m.z);
        if (sx < -30 || sy < -20 || sx > W + 30 || sy > H + 20) continue;
        drawFlag(ctx, sx, sy, dpr, hover?.kind === 'cmark' && hover.c === m, false);
        if (view.scale > 0.08) label(m.name, sx, sy + 16 * dpr, '#9fe8dc');
      }
    }
    if (showSuggested.checked) {
      for (const m of csugg) {
        const [sx, sy] = toScreen(m.x, m.z);
        if (sx < -30 || sy < -20 || sx > W + 30 || sy > H + 20) continue;
        drawFlag(ctx, sx, sy, dpr, hover?.kind === 'csugg' && hover.c === m, true);
        if (view.scale > 0.08) label(m.name + ' ?', sx, sy + 16 * dpr, '#ffc58a');
      }
    }
    ctx.globalAlpha = 1;
    // the town names over every marker, the same size at every zoom, a halo
    // round each so it reads over any zone picture; one that would run into a
    // name already drawn waits for a closer zoom
    if (showTowns.checked) {
      const drawn = [];
      ctx.font = `700 ${13 * dpr}px Georgia, 'Times New Roman', serif`;
      ctx.textAlign = 'center';
      ctx.lineJoin = 'round';
      ctx.lineWidth = 4 * dpr;
      ctx.strokeStyle = 'rgba(12,9,5,0.92)';
      ctx.fillStyle = '#f6ecd4';
      for (const t of towns) {
        const [sx, py] = toScreen(t.x, t.z);
        const sy = py - 15 * dpr; // above the coach that stands at most of them
        const w = ctx.measureText(t.name).width / 2 + 4 * dpr;
        if (sx + w < 0 || sx - w > W || sy < 0 || sy - 13 * dpr > H) continue;
        if (drawn.some(([x, y, hw]) => Math.abs(x - sx) < hw + w && Math.abs(y - sy) < 16 * dpr)) continue;
        drawn.push([sx, sy, w]);
        ctx.strokeText(t.name, sx, sy);
        ctx.fillText(t.name, sx, sy);
      }
      ctx.textAlign = 'start';
      ctx.lineJoin = 'miter';
      ctx.font = `${11 * dpr}px system-ui, sans-serif`;
    }
    // players
    if (showPlayers.checked) {
      for (const p of players) {
        const [sx, sy] = toScreen(p.x, p.z);
        const a = p.facing || 0;
        ctx.save();
        ctx.translate(sx, sy);
        ctx.rotate(-a + Math.PI);
        ctx.fillStyle = p.dead ? '#888' : '#ffffff';
        ctx.strokeStyle = '#000';
        ctx.lineWidth = 2 * dpr;
        ctx.beginPath();
        ctx.moveTo(0, -9 * dpr); ctx.lineTo(6 * dpr, 7 * dpr); ctx.lineTo(0, 4 * dpr); ctx.lineTo(-6 * dpr, 7 * dpr); ctx.closePath();
        ctx.stroke(); ctx.fill();
        ctx.restore();
        ctx.font = `600 ${12 * dpr}px system-ui, sans-serif`;
        ctx.lineWidth = 3 * dpr;
        ctx.strokeStyle = 'rgba(0,0,0,0.8)';
        ctx.strokeText(p.name, sx + 10 * dpr, sy - 8 * dpr);
        ctx.fillStyle = '#ffe680';
        ctx.fillText(p.name, sx + 10 * dpr, sy - 8 * dpr);
        ctx.font = `${11 * dpr}px system-ui, sans-serif`;
      }
    }
    if (paths) paths.draw();
    // the selection
    if (selected) {
      const [sx, sy] = toScreen(selected.x, selected.z);
      ctx.strokeStyle = '#f0c36a';
      ctx.lineWidth = 2 * dpr;
      ctx.beginPath(); ctx.arc(sx, sy, 10 * dpr, 0, Math.PI * 2); ctx.stroke();
    }
  }

  // nearest marker to a screen point
  function pick(sx, sy) {
    let best = null, bd = (10 * dpr) ** 2;
    const px = sx * dpr, py = sy * dpr;
    if (showPlayers.checked) {
      for (const p of players) {
        const [x, y] = toScreen(p.x, p.z);
        const d = (x - px) ** 2 + (y - py) ** 2;
        if (d < bd) { bd = d; best = { kind: 'player', p, x: p.x, z: p.z }; }
      }
    }
    // the layers' markers before the NPCs under them
    if (!best) {
      let bl = (14 * dpr) ** 2;
      if (showCamps.checked) {
        for (const c of camps) {
          const [x, y] = toScreen(c.x, c.z);
          const d = (x - px) ** 2 + (y - py) ** 2;
          if (d < bl) { bl = d; best = { kind: 'camp', c, x: c.x, z: c.z }; }
        }
      }
      if (showCoaches.checked) {
        for (const c of coaches) {
          const [x, y] = toScreen(c.x, c.z);
          const d = (x - px) ** 2 + (y - py) ** 2;
          if (d < bl) { bl = d; best = { kind: 'coach', c, x: c.x, z: c.z }; }
        }
      }
      if (showQuests.checked) {
        for (const g of givers) {
          const [x, y] = toScreen(g.x, g.z);
          const d = (x - px) ** 2 + (y - py) ** 2;
          if (d < bl) { bl = d; best = { kind: 'giver', c: g, x: g.x, z: g.z }; }
        }
      }
      for (const [on, list, kind] of [[showMarks.checked, cmarks, 'cmark'], [showSuggested.checked, csugg, 'csugg']]) {
        if (!on) continue;
        for (const m of list) {
          const [x, y] = toScreen(m.x, m.z);
          const d = (x - px) ** 2 + (y - py) ** 2;
          if (d < bl) { bl = d; best = { kind, c: m, x: m.x, z: m.z }; }
        }
      }
    }
    if (showNPC.checked && !best) {
      for (const n of npcs) {
        const [x, y] = toScreen(n[1], n[2]);
        const d = (x - px) ** 2 + (y - py) ** 2;
        if (d < bd) { bd = d; best = { kind: 'npc', n, x: n[1], z: n[2] }; }
      }
    }
    return best;
  }

  function showInfo(sel) {
    if (!sel) { info.classList.add('hidden'); return; }
    info.classList.remove('hidden');
    if (sel.kind === 'camp') { campInfo(sel.c); return; }
    if (sel.kind === 'coach') { coachInfo(sel.c); return; }
    if (sel.kind === 'giver') { giverInfo(sel.c); return; }
    if (sel.kind === 'cmark') { markInfo(sel.c); return; }
    if (sel.kind === 'csugg') { suggestionInfo(sel.c); return; }
    if (sel.kind === 'npc') {
      const [id, x, z, level, type, flags] = sel.n;
      mount(info, h('strong', null, names[sel.n[6]]), h('div', null, `NPC ${id} · level ${level}${flags & 1 ? ' · dead' : ''}${flags & 2 ? ' · GM spawn' : ''}`),
        h('div', { class: 'mono' }, `${x}, ${z}`),
        h('div', { class: 'row' },
          flags & 2 ? null : button('Open', { class: 'small', onclick: () => go('npcs/' + id) }),
          flags & 2 ? null : button('Move it…', { class: 'small', onclick: () => { moving = { id, name: names[sel.n[6]] }; toast(`Click where ${moving.name} should stand (its height stays; "Move to a character" on its page sets all three)`, 'info'); } }),
          flags & 2 ? null : button('Path…', { class: 'small', title: 'Give it a path to walk', onclick: () => { info.classList.add('hidden'); paths.edit(id); } })));
    } else {
      const p = sel.p;
      mount(info, h('strong', null, p.name), h('div', null, `level ${p.level}${p.dead ? ' · dead' : ''}`), h('div', { class: 'mono' }, `${p.x}, ${p.z}`),
        h('div', { class: 'row' }, button('Open', { class: 'small', onclick: () => go('characters/' + p.serverid) })));
    }
  }

  // input
  let drag = null;
  const pointers = new Map();
  canvas.addEventListener('pointerdown', (e) => {
    canvas.setPointerCapture(e.pointerId);
    pointers.set(e.pointerId, { x: e.offsetX, y: e.offsetY });
    // a press on one of the edited path's points drags the point
    if (pointers.size === 1 && paths.editing && paths.down(e.offsetX, e.offsetY)) { drag = null; return; }
    drag = { x: e.offsetX, y: e.offsetY, cx: view.cx, cz: view.cz, moved: false };
  });
  canvas.addEventListener('pointermove', (e) => {
    if (pointers.has(e.pointerId)) pointers.set(e.pointerId, { x: e.offsetX, y: e.offsetY });
    if (paths.move(e.offsetX, e.offsetY)) return;
    if (pointers.size === 2) {
      const [a, b] = [...pointers.values()];
      const d = Math.hypot(a.x - b.x, a.y - b.y);
      if (drag.pinch) { zoomAt((a.x + b.x) / 2, (a.y + b.y) / 2, d / drag.pinch); }
      drag.pinch = d;
      drag.moved = true;
      return;
    }
    if (drag && pointers.size === 1) {
      const dx = e.offsetX - drag.x, dy = e.offsetY - drag.y;
      if (Math.abs(dx) + Math.abs(dy) > 3) drag.moved = true;
      if (drag.moved) {
        canvas.classList.add('dragging');
        view.cx = drag.cx - dx / view.scale;
        view.cz = drag.cz - dy / view.scale;
        draw();
      }
      return;
    }
    const sel = pick(e.offsetX, e.offsetY);
    const was = hover;
    hover = sel;
    if (sel) {
      tip.classList.remove('hidden');
      tip.classList.toggle('rich', ['camp', 'coach', 'giver', 'cmark', 'csugg'].includes(sel.kind));
      if (sel.kind === 'camp') mount(tip, ...campTip(sel.c));
      else if (sel.kind === 'cmark') mount(tip, h('strong', null, sel.c.name), h('div', null, `community mark · ${sel.c.kind}`), sel.c.note ? h('div', { class: 'muted' }, sel.c.note) : null);
      else if (sel.kind === 'csugg') mount(tip, h('strong', null, sel.c.name), h('div', null, 'suggested, waiting for a GM'), sel.c.note ? h('div', { class: 'muted' }, sel.c.note) : null);
      else if (sel.kind === 'coach') mount(tip, ...coachTip(sel.c));
      else if (sel.kind === 'giver') mount(tip, ...giverTip(sel.c));
      else tip.textContent = sel.kind === 'npc' ? `${names[sel.n[6]]} (${sel.n[3]})` : `${sel.p.name} (${sel.p.level})`;
      tip.style.left = e.offsetX + 14 + 'px';
      tip.style.top = e.offsetY + 10 + 'px';
    } else tip.classList.add('hidden');
    if ((was?.c || null) !== (sel?.c || null)) draw();
  });
  const up = async (e) => {
    pointers.delete(e.pointerId);
    canvas.classList.remove('dragging');
    if (paths.up()) { if (pointers.size === 0) drag = null; return; }
    if (drag && !drag.moved && pointers.size === 0) {
      if (moving) {
        const [x, z] = toWorld(e.offsetX, e.offsetY);
        const m = moving;
        moving = null;
        try {
          const out = await op('update_row', { table: 'npcs', key: { id: m.id }, values: { x_coord: Math.round(x * 10) / 10, z_coord: Math.round(z * 10) / 10, world } });
          toast(m.name + ' moved', 'ok', out.live || '');
          setTimeout(loadMarkers, 1500);
        } catch (err) { toast(err.message, 'error'); }
      } else if (paths.editing) {
        paths.click(e.offsetX, e.offsetY);
      } else {
        selected = pick(e.offsetX, e.offsetY);
        if (selected) tip.classList.add('hidden'); // the box below says it all
        showInfo(selected);
        draw();
      }
    }
    if (pointers.size === 0) drag = null;
  };
  canvas.addEventListener('pointerup', up);
  canvas.addEventListener('pointercancel', up);
  canvas.addEventListener('pointerleave', () => tip.classList.add('hidden'));
  function zoomAt(sx, sy, f) {
    const [wx, wz] = toWorld(sx, sy);
    view.scale = Math.max(0.002, Math.min(8, view.scale * f));
    const [nx, nz] = toWorld(sx, sy);
    view.cx += wx - nx;
    view.cz += wz - nz;
    draw();
  }
  canvas.addEventListener('wheel', (e) => { e.preventDefault(); zoomAt(e.offsetX, e.offsetY, e.deltaY < 0 ? 1.25 : 0.8); }, { passive: false });

  function fit() {
    if (!npcs.length && !players.length) return;
    let x0 = Infinity, z0 = Infinity, x1 = -Infinity, z1 = -Infinity;
    for (const n of npcs) { x0 = Math.min(x0, n[1]); x1 = Math.max(x1, n[1]); z0 = Math.min(z0, n[2]); z1 = Math.max(z1, n[2]); }
    for (const p of players) { x0 = Math.min(x0, p.x); x1 = Math.max(x1, p.x); z0 = Math.min(z0, p.z); z1 = Math.max(z1, p.z); }
    const r = wrap.getBoundingClientRect();
    view.cx = (x0 + x1) / 2;
    view.cz = (z0 + z1) / 2;
    view.scale = Math.min(r.width / Math.max(500, x1 - x0), r.height / Math.max(500, z1 - z0)) * 0.9;
  }

  async function loadLayers() {
    op('map_quests', { world }).then((out) => { givers = out.givers; draw(); }, (e) => toast(e.message, 'error'));
    loadCommunity();
    try {
      const out = await op('map_layers', { world });
      camps = out.camps; coaches = out.coaches; towns = out.towns; you = out.you;
      draw();
    } catch (e) { toast(e.message, 'error'); }
  }

  // quest givers: what a hover says, and the info box
  const CLASS_ABBR = ['WAR', 'RAN', 'PAL', 'SK', 'MNK', 'BRD', 'RGE', 'DRD', 'SHA', 'CL', 'MAG', 'NEC', 'ENC', 'WIZ', 'ALC'];
  const classesOf = (q) => (q.classes.length ? q.classes.map((c) => CLASS_ABBR[c] || c).join('/') : 'any class');
  function giverTip(g) {
    const live = g.quests.filter((q) => q.status === 'in the game').length;
    return [h('strong', null, 'Quests: ' + g.name),
      h('div', null, `${g.quests.length} quest${g.quests.length === 1 ? '' : 's'}` + (live ? ` · ${live} in the game` : ' · drafts only')),
      h('div', { class: 'muted' }, g.quests.slice(0, 4).map((q) => q.name).join(', ') + (g.quests.length > 4 ? ', …' : ''))];
  }
  function giverInfo(g) {
    mount(info, h('strong', null, 'Quests: ' + g.name),
      h('div', { class: 'quest-list' }, ...g.quests.map((q) => h('div', { class: 'small' },
        h('a', { href: '#/quests/' + q.questid }, q.name || 'quest ' + q.questid),
        ` · ${classesOf(q)} · levels ${q.minlevel}-${q.maxlevel} · `,
        h('span', { class: q.status === 'in the game' ? 'in-game' : 'not-in' }, q.status)))),
      // a target found on the map as the search box finds it
      g.targets.length ? h('div', { class: 'small muted' }, 'Its quests send players to: ',
        ...g.targets.flatMap((t, i) => [i ? ', ' : null, h('a', { href: '#', title: 'Find it on the map',
          onclick: (e) => { e.preventDefault(); find.value = t; find.dispatchEvent(new Event('input')); } }, t)])) : null,
      h('div', { class: 'mono small' }, `${g.x}, ${g.z}`),
      h('div', { class: 'row' }, button('Open', { class: 'small', onclick: () => go('npcs/' + g.id) }),
        teleportButton(you ? `Teleport ${you.name} here` : 'Teleport a character here…', { npc: g.id })));
  }

  // the community's marks: those on every map, and the places suggested
  function loadCommunity() {
    op('map_marks', { world }).then((out) => { cmarks = out.marks; kinds = out.kinds; draw(); }, (e) => toast(e.message, 'error'));
    op('map_suggestions', { world, status: 'waiting' }).then((out) => { csugg = out.suggestions; kinds = out.kinds; draw(); }, (e) => toast(e.message, 'error'));
  }
  function markInfo(m) {
    mount(info, h('strong', null, m.name), h('div', null, `community mark · ${m.kind}` + (m.source === 'gm' ? " · a GM's" : '')),
      m.note ? h('div', { class: 'small' }, m.note) : null,
      h('div', { class: 'mono small' }, `${m.x}, ${m.z}`),
      h('div', { class: 'row' }, button('Edit or delete…', { class: 'small', onclick: () => go('tables/mapmarks/' + m.id) })));
  }
  function suggestionInfo(sg) {
    const kind = h('select', { 'aria-label': 'Kind' }, ...kinds.map((k) => h('option', { value: k }, k)));
    const decide = async (name, args, done) => {
      try {
        const out = await op(name, args);
        toast(done(out), 'ok', out.change && out.change.live ? out.change.live : '');
        selected = null; showInfo(null);
        loadCommunity();
      } catch (err) { toast(err.message, 'error'); }
    };
    mount(info, h('strong', null, sg.name), h('div', null, `suggested · sender ${sg.sender} · ${sg.created}`),
      sg.note ? h('div', { class: 'small' }, '“', sg.note, '”') : null,
      sg.near.length ? h('div', { class: 'small muted' }, 'Near it already: ' + sg.near.map((m) => `${m.name} (${m.distance} off)`).join(', ')) : null,
      h('div', { class: 'mono small' }, `${sg.x}, ${sg.z}`),
      h('div', { class: 'row' }, kind,
        button('Accept', { class: 'small primary', title: 'Put it on every map as it is (Map suggestions edits it first)', onclick: () => decide('accept_map_suggestion', { id: sg.id, kind: kind.value }, (out) => out.message) }),
        button('Dismiss', { class: 'small ghost', onclick: () => decide('dismiss_map_suggestion', { id: sg.id }, () => 'Dismissed') }),
        button('Edit first…', { class: 'small ghost', onclick: () => go('mapmarks') })));
  }

  // XP camps: what a hover says, and the info box (map_camp: its loot)
  function campTip(c) {
    if (!c.tele) {
      return [h('strong', null, 'Camp: ' + c.label), h('div', null, `levels ${c.levels || '?'} here` + (c.guide ? ` · the map's ${c.guide}` : '') + " · EQOA-Data's map (not #tele)"),
        c.rare.length ? h('div', null, 'Rare: ' + c.rare.map((r) => r.name + (r.level ? ` (${r.level})` : '')).join(', ')) : null];
    }
    return [h('strong', null, 'XP camp: ' + c.label), h('div', null, `levels ${c.levels || '?'} here` + (c.guide ? ` · the guide's ${c.guide}` : '') + ` · #tele ${c.key}`),
      c.note ? h('div', { class: 'muted' }, c.note) : null,
      c.rare.length ? h('div', null, 'Rare: ' + c.rare.map((r) => r.name + (r.level ? ` (${r.level})` : '')).join(', ')) : null];
  }
  function teleportButton(label, args) {
    return button(label, {
      class: 'small', title: 'teleport_character: where it stands (online) or its next login (offline)',
      onclick: async () => {
        let character = you?.serverid;
        if (!you) {
          const v = await formBox({ title: label, submitLabel: 'Teleport', fields: [{ name: 'character', label: 'The character to move (its name)' }] });
          if (!v || !v.character.trim()) return;
          character = v.character.trim();
        }
        try {
          const out = await op('teleport_character', { character, ...args });
          toast(out.message || 'Teleported', 'ok');
        } catch (err) { toast(err.message, 'error'); }
      },
    });
  }
  async function campInfo(c) {
    const loot = h('div', { class: 'muted small' }, 'Loot: …');
    mount(info, h('strong', null, (c.tele ? 'XP camp: ' : 'Camp: ') + c.label),
      h('div', null, (c.tele ? `#tele ${[c.key, ...c.aliases].join(', ')}` : "EQOA-Data's map: not a #tele or Teleporter camp") +
        ` · levels ${c.levels || '?'} here` + (c.guide ? ` (the ${c.tele ? 'guide' : 'map'}'s ${c.guide})` : '')),
      c.note ? h('div', { class: 'muted' }, c.note) : null,
      c.creatures.length ? h('div', { class: 'small' }, 'Creatures: ' + c.creatures.join(', ')) : null,
      ...c.rare.map((r) => h('div', { class: 'small' }, `Rare: ${r.name}` + (r.level ? ` (level ${r.level})` : ' (none here)') + (r.drops.length ? ' · drops ' + r.drops.join(', ') : ''))),
      loot,
      h('div', { class: 'mono small' }, `${c.x}, ${c.z}` + (c.fallback ? ' (its creature is not loaded: the place as written)' : '')),
      h('div', { class: 'row' }, teleportButton(you ? `Teleport ${you.name} here` : 'Teleport a character here…',
        c.tele ? { place: c.key } : { x: c.x, y: c.y, z: c.z, world: c.world })));
    try {
      const out = await op('map_camp', { camp: c.key });
      mount(loot, out.loot.length ? h('div', null, ...out.loot.map((t) => h('div', null,
        `${t.table}: ${t.chances && t.chances.length ? `rolls at ${t.chances.map((p) => `${p}%`).join(', ')} a kill` : `${t.chance}% a kill × ${t.rolls}`}, ${t.count} items at level ${out.level}` + (t.items.length ? ` (${t.items.join(', ')}${t.count > t.items.length ? ', …' : ''})` : '')))) : 'No loot table is bound to its creatures.');
    } catch (err) { mount(loot, err.message); }
  }

  // coachRoutes is the live game's coach network as pairs of this world's
  // coachmen (each pair once), by the towns each coach's `live` names;
  // a town no coachman serves here (Oggok) draws no line
  let routesFor = null, routePairs = [];
  function coachRoutes() {
    if (routesFor === coaches) return routePairs;
    const byTown = new Map(coaches.map((c) => [c.town, c]));
    const seen = new Set();
    routePairs = [];
    for (const c of coaches) {
      for (const t of c.live) {
        const o = byTown.get(t);
        if (!o || o === c) continue;
        const key = [c.id, o.id].sort().join('|');
        if (seen.has(key)) continue;
        seen.add(key);
        routePairs.push([c, o]);
      }
    }
    routesFor = coaches;
    return routePairs;
  }

  // coaches: what a hover says, and the info box
  function coachTip(c) {
    return [h('strong', null, 'Coach: ' + c.town), h('div', null, c.name),
      h('div', { class: 'muted' }, `runs to ${c.routes.length} towns` + (c.live.length ? ` · the live game's: ${c.live.join(', ')}` : ''))];
  }
  function coachInfo(c) {
    mount(info, h('strong', null, 'Coach: ' + c.town), h('div', null, c.name + (c.named ? '' : ' (no town of its own)')),
      h('div', { class: 'small' }, 'Its coach runs to: ' + (c.routes.join(', ') || 'none (no coach of this world it runs to)')),
      h('div', { class: 'small muted' }, c.routed
        ? 'A player is offered the ones whose stable ledger it has signed; a GM every coach town of the world.'
        : 'Its town is not on the coach network: it offers every coach town of the world, ledgers or not.'),
      c.live.length ? h('div', { class: 'small muted' }, "The live game's coach ran to: " + c.live.join(', ')) : null,
      h('div', { class: 'mono small' }, `${c.x}, ${c.z}`),
      h('div', { class: 'row' }, button('Open', { class: 'small', onclick: () => go('npcs/' + c.id) }),
        teleportButton(you ? `Teleport ${you.name} here` : 'Teleport a character here…', { npc: c.id })));
  }

  async function loadMarkers(first = false) {
    try {
      const out = await op('map_markers', { world });
      npcs = out.npcs; names = out.names; players = out.players;
      showStatus();
      if (first) {
        const f = focus !== null ? npcs.find((n) => n[0] === focus) : null;
        if (f) { view.cx = f[1]; view.cz = f[2]; view.scale = 0.8; selected = { kind: 'npc', n: f, x: f[1], z: f[2] }; showInfo(selected); }
        else if (at && at.length === 2 && at.every(Number.isFinite)) { view.cx = at[0]; view.cz = at[1]; view.scale = 0.8; }
        else fit();
        paths.loadWorld();
        if (f && modeSeg === 'path') { info.classList.add('hidden'); paths.edit(f[0]); }
      }
      draw();
    } catch (e) { toast(e.message, 'error'); }
  }
  async function loadPlayers() {
    try {
      const out = await op('map_markers', { world });
      // the NPCs too: those that walk (a wander, a path) move on the map
      npcs = out.npcs; names = out.names; players = out.players;
      draw();
    } catch { /* next time */ }
  }
  let terrainNote = '';
  function loadTerrain() {
    terrain?.cancel();
    terrain = discTerrain(world, () => draw(), (msg) => { terrainNote = msg; showStatus(); });
  }
  function showStatus() {
    status.textContent = `${npcs.length.toLocaleString()} NPCs · ${players.length} players` + (terrainNote ? ' · ' + terrainNote : '');
  }

  worldSel.addEventListener('change', async () => {
    if (paths.editing && !(await paths.close())) { worldSel.value = String(world); return; }
    world = Number(worldSel.value);
    store('map.world', String(world));
    selected = null; showInfo(null);
    loadLayers(); // beside the markers, not after: they are a few dozen
    await loadMarkers(true);
    loadTerrain();
  });
  find.addEventListener('input', debounce(() => {
    draw();
    const q = find.value.trim().toLowerCase();
    if (!q) return;
    const p = players.find((x) => x.name.toLowerCase().includes(q));
    const n = npcs.find((x) => names[x[6]].toLowerCase().includes(q));
    const t = p ? { x: p.x, z: p.z } : n ? { x: n[1], z: n[2] } : null;
    if (t) { view.cx = t.x; view.cz = t.z; view.scale = Math.max(view.scale, 0.3); draw(); }
  }, 300));
  [showNPC, showPlayers, showTerrain].forEach((c) => c.addEventListener('change', draw));
  showCamps.addEventListener('change', () => { store('map.camps', showCamps.checked ? '1' : '0'); draw(); });
  showCoaches.addEventListener('change', () => { store('map.coaches', showCoaches.checked ? '1' : '0'); draw(); });
  showQuests.addEventListener('change', () => { store('map.quests', showQuests.checked ? '1' : '0'); draw(); });
  showTowns.addEventListener('change', () => { store('map.towns', showTowns.checked ? '1' : '0'); draw(); });
  showMarks.addEventListener('change', () => { store('map.cmarks', showMarks.checked ? '1' : '0'); draw(); });
  showSuggested.addEventListener('change', () => { store('map.csugg', showSuggested.checked ? '1' : '0'); draw(); });

  loadLayers();
  await loadMarkers(true);
  loadTerrain();
  const timer = setInterval(loadPlayers, 3000);
  return { leave: () => { clearInterval(timer); ro.disconnect(); terrain?.cancel(); paths.leave(); } };
}

// An XP camp's badge: a gold plate with XP on it, centred on (x, y) in the
// canvas's pixels (d its device pixel ratio), lit when the pointer is on it.
// a #tele camp's badge, or (map) one of the map's other camps': smaller, paler
function drawXP(ctx, x, y, d, hot, map = false) {
  if (map) d *= 0.8;
  const w = 24 * d, ht = 15 * d, r = 4 * d;
  ctx.save();
  ctx.beginPath();
  ctx.moveTo(x - w / 2 + r, y - ht / 2);
  ctx.arcTo(x + w / 2, y - ht / 2, x + w / 2, y + ht / 2, r);
  ctx.arcTo(x + w / 2, y + ht / 2, x - w / 2, y + ht / 2, r);
  ctx.arcTo(x - w / 2, y + ht / 2, x - w / 2, y - ht / 2, r);
  ctx.arcTo(x - w / 2, y - ht / 2, x + w / 2, y - ht / 2, r);
  ctx.closePath();
  ctx.fillStyle = hot ? '#fff1b8' : map ? '#d9c79c' : '#f0c36a';
  ctx.strokeStyle = '#1a1206';
  ctx.lineWidth = 2 * d;
  ctx.fill();
  ctx.stroke();
  ctx.fillStyle = '#2a1c05';
  ctx.font = `800 ${10 * d}px system-ui, sans-serif`;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  ctx.fillText('XP', x, y + 0.5 * d);
  ctx.restore();
}

// A coach's horseshoe, open side up as the stables' signs hang it: a thick
// iron U with its nail holes and the heel's calkins.
function drawHorseshoe(ctx, x, y, d, hot) {
  const r = 6.5 * d;
  ctx.save();
  ctx.lineCap = 'butt';
  const shoe = () => {
    ctx.beginPath();
    ctx.arc(x, y - 1 * d, r, -0.12 * Math.PI, 1.12 * Math.PI);
  };
  shoe();
  ctx.strokeStyle = '#120d08';
  ctx.lineWidth = 7 * d;
  ctx.stroke();
  shoe();
  ctx.strokeStyle = hot ? '#f3e2c4' : '#c8a678';
  ctx.lineWidth = 4.2 * d;
  ctx.stroke();
  // the calkins at the heels
  ctx.fillStyle = '#120d08';
  for (const a of [-0.12 * Math.PI, 1.12 * Math.PI]) {
    const hx = x + r * Math.cos(a), hy = y - 1 * d + r * Math.sin(a);
    ctx.fillRect(hx - 2.6 * d, hy - 3.2 * d, 5.2 * d, 2.4 * d);
  }
  // the nail holes
  ctx.fillStyle = '#3a2a18';
  for (const a of [0.08, 0.3, 0.5, 0.7, 0.92]) {
    const t = a * Math.PI;
    ctx.beginPath();
    ctx.arc(x + r * Math.cos(t), y - 1 * d + r * Math.sin(t), 0.9 * d, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.restore();
}

// A quest giver's mark: a "!" on a round plate, gold for one with a quest in
// the game, grey for one with drafts only.
function drawQuest(ctx, x, y, d, hot, live) {
  const r = 7.5 * d;
  ctx.save();
  ctx.beginPath();
  ctx.arc(x, y, r, 0, Math.PI * 2);
  ctx.fillStyle = live ? (hot ? '#fff1b8' : '#f5c542') : (hot ? '#d9dce3' : '#8a8f99');
  ctx.strokeStyle = '#14100a';
  ctx.lineWidth = 2 * d;
  ctx.fill();
  ctx.stroke();
  ctx.fillStyle = '#1b1406';
  ctx.font = `900 ${12 * d}px system-ui, sans-serif`;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  ctx.fillText('!', x, y + 0.5 * d);
  ctx.restore();
}

// A coach's marker: the stables' horseshoe off the disc when it has been
// read (img), on a dark disc so it reads over the terrain, else one of ours.
function drawCoach(ctx, x, y, d, hot, img) {
  if (!img) { drawHorseshoe(ctx, x, y, d, hot); return; }
  const s = 18 * d;
  ctx.save();
  ctx.beginPath();
  ctx.arc(x, y, s * 0.62, 0, Math.PI * 2);
  ctx.fillStyle = hot ? 'rgba(243,226,196,0.9)' : 'rgba(18,13,8,0.75)';
  ctx.fill();
  ctx.drawImage(img, x - s / 2, y - s / 2, s, s);
  ctx.restore();
}

// A community map mark: a pennant on a pole planted at (x, y), teal for one on
// every map, orange and hollow for one waiting for a GM.
function drawFlag(ctx, x, y, d, hot, suggested) {
  ctx.save();
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  // the pole, its foot on the place
  ctx.strokeStyle = '#0b0d10';
  ctx.lineWidth = 3.4 * d;
  ctx.beginPath(); ctx.moveTo(x - 4 * d, y + 6 * d); ctx.lineTo(x - 4 * d, y - 9 * d); ctx.stroke();
  ctx.strokeStyle = hot ? '#ffffff' : '#d9dce3';
  ctx.lineWidth = 1.6 * d;
  ctx.beginPath(); ctx.moveTo(x - 4 * d, y + 6 * d); ctx.lineTo(x - 4 * d, y - 9 * d); ctx.stroke();
  // the pennant
  ctx.beginPath();
  ctx.moveTo(x - 3.2 * d, y - 9 * d); ctx.lineTo(x + 8 * d, y - 5.5 * d); ctx.lineTo(x - 3.2 * d, y - 2 * d); ctx.closePath();
  ctx.strokeStyle = '#0b0d10';
  ctx.lineWidth = 2 * d;
  ctx.stroke();
  if (suggested) {
    ctx.fillStyle = hot ? 'rgba(255,214,170,0.95)' : 'rgba(255,170,90,0.35)';
    ctx.fill();
    ctx.strokeStyle = hot ? '#fff1e0' : '#ff9a3d';
    ctx.lineWidth = 1.4 * d;
    ctx.setLineDash([2.5 * d, 1.8 * d]);
    ctx.stroke();
  } else {
    ctx.fillStyle = hot ? '#c8fff5' : '#3fd0b8';
    ctx.fill();
  }
  ctx.restore();
}

// A legend's icon: a small canvas with one marker drawn on it.
function legendIcon(paint) {
  const c = h('canvas', { width: 26, height: 18, class: 'legend-icon' });
  paint(c.getContext('2d'));
  return c;
}
