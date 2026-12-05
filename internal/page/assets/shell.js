'use strict';

const TEXT = {
  accepted: 'Ricevuto da lavagna · non ancora consegnato all’agente',
  returned: 'Consegnato al terminale',
  received: 'Letto dall’agente · l’agente lavora',
  read: 'Letto dall’agente',
  unread: 'Consegnato al terminale, ma il turno è terminato prima che l’agente lo leggesse.',
  'unread-aborted': 'Consegnato al terminale, ma il turno si è interrotto prima che l’agente lo leggesse.',
  ended: 'L’agente ha terminato il turno prima di chiudere la frontiera. Il tuo feedback è conservato.',
  aborted: 'Il turno dell’agente è stato interrotto. La frontiera non è stata chiusa e il tuo feedback è conservato.',
  unwitnessed: 'stato in tempo reale non disponibile',
  detached: 'Questa scheda non è più collegata alla conversazione',
  closed: 'Frontiera chiusa, torna al terminale',
  reconnecting: 'Riconnessione a lavagna…',
  uncertain: 'Consegna non riuscita: l’agente è stato interrotto. I messaggi inviati sono tornati in bozza: puoi reinviarli.',
  idle: 'Non devi rispondere: l’agente chiude la fase o apre altre domande.',
  paused: 'L’agente sta riprendendo l’attesa: la bozza è conservata e potrai inviarla tra poco.',
};
const STAGES = {
  connecting: ['Collegamento a lavagna…', ''],
  user: ['Tocca a te', null],
  reconnecting: ['Riconnessione a lavagna…', TEXT.reconnecting],
  uncertain: ['Consegna non riuscita', TEXT.uncertain],
  sending: ['Invio in corso…', 'Invio in corso…'],
  inactive: ['Round non più attivo', ''],
  paused: ['In attesa dell’agente', TEXT.paused],
  idle: ['Nessuna domanda aperta', TEXT.idle],
  accepted: ['Inviato', TEXT.accepted],
  returned: ['Consegnato al terminale', TEXT.returned],
  waiting: ['Consegnato al terminale', TEXT.returned],
  received: ['L’agente lavora', TEXT.received],
  read: ['Letto dall’agente', TEXT.read],
  unread: ['Grilling ancora aperto', TEXT.unread],
  'unread-aborted': ['Turno interrotto', TEXT['unread-aborted']],
  ended: ['Grilling ancora aperto', TEXT.ended],
  aborted: ['Turno interrotto', TEXT.aborted],
  detached: ['Scheda non collegata', TEXT.detached],
  closed: ['Concluso', TEXT.closed],
};
const ORDER = ['', 'accepted', 'returned', 'received', 'unread', 'ended', 'aborted', 'unread-aborted'];
const DEGRADED = ['returned', 'waiting', 'read'];
const OVERVIEW = ':overview';
const RECORD_KEY = 'lavagna:' + location.pathname;
const CACHE_NAME = 'lavagna:' + location.pathname;
const RELOAD_KEY = 'lavagna:reload:' + location.pathname;
const VIEW_URL = new URL('view.json', location.href).href;
const BUILD = document.querySelector('meta[name="lavagna-build"]').content;
const DRAFT_VERSION = 1;
const SALVAGED = ['text', 'editor', 'composer', 'free', 'answer', 'messages', 'comments'];
const RETRY_MS = 250;
const MAX_RETRY_MS = 1200;
const COUNTER_FROM = 0.75;
const MAX_FRAME_HEIGHT = 100000;
const LINE_SEPARATORS = new RegExp('[' + String.fromCharCode(0x2028, 0x2029) + ']', 'g');

const $ = selector => document.querySelector(selector);
const composer = $('#composer');
const PHONE = matchMedia('(max-width: 640px)');
const WIDE = matchMedia('(min-width: 1024px)');
const encoder = new TextEncoder();

let view = null;
let record = null;
let active = null;
let content = null;
let centerKey = '';
let frameKey = '';
let threadKey = '';
let live = false;
let detached = false;
let closed = false;
let inactive = false;
let sending = false;
let leaving = false;
let refusal = '';
let uploading = 0;
let imageRefusal = '';
let snapshotURL = null;
let expanded = false;
let sheet = false;
let collapsed = false;
let acceptedLive = null;
let salvaged = '';
let lastSavedRaw = null;
let lastOptionSent = '';
let eventSource = null;
let retryDelay = RETRY_MS;
let retryTimer = null;
let swRegistration = null;
const renders = new Set();

function blank() {
  return { version: DRAFT_VERSION, call: '', active: null, questions: {}, overview: thread(), seen: {}, heard: {}, batch: null, delivery: null, submission: null };
}

function thread() { return { messages: [], images: [], composer: '', notes: [] }; }

function callNumber(call) { return Number(String(call || '').replace(/^c/, '')) || 0; }

function stored() {
  let raw = null;
  try { raw = localStorage.getItem(RECORD_KEY); } catch { }
  if (raw === null) return {};
  try {
    const value = JSON.parse(raw);
    if (value && value.version === DRAFT_VERSION) return { record: value, raw };
  } catch { }
  return { unreadable: raw };
}

function salvage(raw) {
  const texts = [];
  const walk = (value, name) => {
    if (typeof value === 'string') {
      if (SALVAGED.includes(name) && value.trim()) texts.push(value.trim());
    } else if (value && typeof value === 'object') {
      for (const [field, inner] of Object.entries(value)) walk(inner, Array.isArray(value) ? name : field);
    }
  };
  try { walk(JSON.parse(raw), ''); } catch { return raw.trim(); }
  return texts.join('\n\n');
}

function save() {
  if (!record) return;
  let currentRaw = null;
  try { currentRaw = localStorage.getItem(RECORD_KEY); } catch { }
  if (currentRaw !== null && currentRaw !== lastSavedRaw) {
    const other = stored().record;
    if (other && callNumber(other.call) > callNumber(record.call)) return;
  }
  const delivered = record.delivery && ORDER.indexOf(record.delivery.stage) >= ORDER.indexOf('returned');
  const payload = delivered && record.batch ? { ...record, batch: null } : record;
  try {
    const serialized = JSON.stringify(payload);
    if (serialized === currentRaw) {
      lastSavedRaw = serialized;
      return;
    }
    localStorage.setItem(RECORD_KEY, serialized);
    lastSavedRaw = serialized;
  } catch { }
}

function track(task) {
  renders.add(task);
  task.then(() => renders.delete(task), () => renders.delete(task));
  return task;
}

function questions() { return view ? view.phase.questions : []; }

function question(id) { return questions().find(q => q.id === id) || null; }

function number(id) {
  const index = questions().findIndex(q => q.id === id);
  return index === -1 ? id : 'Q' + (index + 1);
}

function label(id) { return id === OVERVIEW ? 'Panoramica' : number(id); }

function answerable(q) { return q.status === 'open' && q.round === view.phase.round; }

function serverThread(id) {
  if (id === OVERVIEW) return view.phase.overview;
  const q = question(id);
  return q ? q.thread : [];
}

function agentCount(id) { return serverThread(id).filter(m => m.author === 'agent').length; }

function received(submission) {
  const from = m => m.author === 'user' && m.submission === submission;
  return view.phase.overview.some(from) || questions().some(q => q.thread.some(from));
}

function key(q, answer) {
  if (answer.choice) {
    const index = q.options.findIndex(o => o.id === answer.choice);
    return index === -1 ? '?' : String.fromCharCode(65 + index);
  }
  return answer.text && answer.text.trim() ? '✎' : '';
}

function draftOf(id) {
  if (id === OVERVIEW) return record.overview;
  if (!record.questions[id]) record.questions[id] = thread();
  return record.questions[id];
}

function peek(id) { return id === OVERVIEW ? record.overview : record.questions[id] || null; }

function sameAnswer(a, b) {
  return (a.choice || '') === (b.choice || '') && (a.text || '').trim() === (b.text || '').trim();
}

function ledgerAnswer(q) {
  if (!q.answer) return {};
  return q.answer.choice ? { choice: q.answer.choice } : { text: q.answer.text || '' };
}

function baseline(q) {
  if (record.batch && answerable(q)) {
    const sent = record.batch.questions[q.id];
    if (!sent) return {};
    return sent.choice ? { choice: sent.choice } : sent.answer ? { text: sent.answer } : {};
  }
  return ledgerAnswer(q);
}

function answerOf(q) {
  if (!answerable(q)) return ledgerAnswer(q);
  const draft = peek(q.id);
  return draft && draft.answer ? draft.answer : baseline(q);
}

function stagedChoice(q) {
  const draft = peek(q.id);
  return answerable(q) && draft && draft.answer && !sameAnswer(draft.answer, baseline(q));
}

function stagedMessages(draft) {
  const texts = draft.messages.map(m => m.text);
  if (draft.composer.trim()) texts.push(draft.composer.trim());
  return texts;
}

function staged() {
  const items = [];
  const each = (id, draft) => {
    if (!draft) return;
    const messages = stagedMessages(draft).length;
    if (messages) items.push({ id, kind: 'msg', count: messages });
    if (draft.images.length) items.push({ id, kind: 'shot', count: draft.images.length });
  };
  for (const q of questions()) {
    if (stagedChoice(q)) items.push({ id: q.id, kind: 'choice', count: 1, key: key(q, answerOf(q)) || 'nessuna' });
    each(q.id, peek(q.id));
  }
  each(OVERVIEW, record.overview);
  return items;
}

function stagedCount(items) { return items.reduce((total, item) => total + item.count, 0); }

function encodedBytes(text) {
  const separators = (text.match(LINE_SEPARATORS) || []).length;
  return encoder.encode(JSON.stringify(text)).length - 2 + 3 * separators;
}

function textBytes() {
  let total = 0;
  for (const q of questions()) {
    const draft = peek(q.id);
    if (draft) for (const text of stagedMessages(draft)) total += encodedBytes(text);
    const answer = answerOf(q);
    if (answerable(q) && !answer.choice && answer.text && answer.text.trim()) total += encodedBytes(answer.text.trim());
  }
  for (const text of stagedMessages(record.overview)) total += encodedBytes(text);
  return total;
}

function imageCount() {
  let total = record.overview.images.length;
  for (const id in record.questions) total += record.questions[id].images.length;
  return total;
}

function named(q, answer) {
  if (answer.choice) return answer.key || (q ? key(q, answer) : '?');
  return '«' + answer.text.trim() + '»';
}

function reconcile(prev) {
  for (const id of Object.keys(record.questions)) {
    if (!question(id)) delete record.questions[id];
  }
  if (record.overview) {
    record.overview.messages = record.overview.messages.filter(m => !m.from || !received(m.from));
    record.overview.images = record.overview.images.filter(image => !image.from || !received(image.from));
  }
  const batch = record.batch;
  if (batch && received(batch.submission)) record.batch = null;
  if (record.delivery && record.delivery.call !== view.call) {
    const delivered = ORDER.indexOf(record.delivery.stage) >= ORDER.indexOf('returned');
    if (record.batch && !delivered) restore(record.batch);
    record.batch = null;
    record.delivery = null;
    record.submission = null;
    inactive = false;
    refusal = '';
  }
  for (const q of questions()) {
    const draft = peek(q.id);
    const old = prev && prev.phase.questions.find(p => p.id === q.id);
    if (draft) {
      draft.messages = draft.messages.filter(m => !m.from || !received(m.from));
      draft.images = draft.images.filter(image => !image.from || !received(image.from));
    }
    const answer = draft && draft.answer;
    if (answer && !answerable(q)) {
      const decided = ledgerAnswer(q);
      if (q.status === 'settled' && (answer.choice || answer.text && answer.text.trim()) && !sameAnswer(answer, decided)) {
        draftOf(q.id).notes.push('Chiusa con ' + (decided.choice ? key(q, decided) : 'la risposta libera') + '; la tua bozza ' + named(old, answer) + ' non è stata inviata. Scrivilo qui se vuoi riaprirla.');
      }
      delete draft.answer;
      delete draft.free;
    } else if (answer && answer.choice && !q.options.some(o => o.id === answer.choice)) {
      draft.notes.push('La tua scelta ' + named(old, answer) + ' non esiste più nella nuova versione');
      delete draft.answer;
    } else if (!answer && old && old.version !== q.version && old.answer && old.answer.choice && !q.options.some(o => o.id === old.answer.choice)) {
      draftOf(q.id).notes.push('La tua scelta ' + key(old, old.answer) + ' non esiste più nella nuova versione');
    }
  }
  record.call = view.call;
}

function restore(batch) {
  const back = (id, sent) => {
    if (!sent) return;
    if (id !== OVERVIEW && !question(id)) return;
    const draft = draftOf(id);
    const from = batch.submission;
    draft.messages = (sent.messages || []).map(text => ({ text, from })).concat(draft.messages);
    draft.images = (sent.images || []).map(image => ({ ...image, from })).concat(draft.images);
    const q = question(id);
    if (q && answerable(q) && !draft.answer) {
      if (sent.choice && q.options.some(o => o.id === sent.choice)) {
        draft.answer = { choice: sent.choice, key: key(q, { choice: sent.choice }) };
      } else if (sent.answer) {
        draft.answer = { text: sent.answer };
        draft.free = sent.answer;
        if (active === q.id) {
          const el = $('#free-text');
          if (el && el.value !== sent.answer) el.value = sent.answer;
        }
      }
    }
  };
  for (const id in batch.questions) back(id, batch.questions[id]);
  back(OVERVIEW, batch.overview);
}

function markUncertain() {
  const d = delivery();
  if (!d || d.stage !== 'accepted' || d.submission !== acceptedLive || !record.batch) return;
  restore(record.batch);
  record.batch = null;
  record.delivery = { call: d.call, submission: null, stage: '', unwitnessed: false, uncertain: true };
  save();
}

function noteAccepted() {
  const d = delivery();
  if (live && d && d.stage === 'accepted') acceptedLive = d.submission;
}

function changed(rail = true) {
  if (!record.delivery || !record.delivery.stage) record.submission = null;
  if (!inactive) refusal = '';
  save();
  if (rail) renderRail();
  updateFooter();
}

function delivery() { return record && record.delivery && view && record.delivery.call === view.call ? record.delivery : null; }

function sentThisCall() { return Boolean(delivery() && delivery().stage); }

function frozen() { return sending || detached || closed || !view; }

function phase() {
  if (closed) return 'closed';
  if (detached) return 'detached';
  if (!view) return 'connecting';
  if (sending) return 'sending';
  const d = delivery();
  if (d && d.stage) {
    if (d.stage === 'returned') return live ? 'returned' : 'waiting';
    if (d.stage === 'received') return live && !d.unwitnessed ? 'received' : 'read';
    if (d.stage === 'accepted' && !live) return 'reconnecting';
    return d.stage;
  }
  if (view.paused) return !live ? 'reconnecting' : view.phase.questions.some(q => q.status === 'open') ? 'paused' : 'idle';
  if (d && d.uncertain) return 'uncertain';
  if (inactive) return 'inactive';
  return live ? 'user' : 'reconnecting';
}

function advance(receipt) {
  const d = delivery();
  if (!d) return;
  if (receipt.unwitnessed) d.unwitnessed = true;
  if (ORDER.indexOf(receipt.stage) > ORDER.indexOf(d.stage)) d.stage = receipt.stage;
}

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.append(text);
  if (className) node.className = className;
  return node;
}

function setText(node, text) {
  if (node.textContent !== text) node.textContent = text;
}

function button(text, className) {
  const node = element('button', text, className);
  node.type = 'button';
  return node;
}

function fmt(text) {
  const fragment = document.createDocumentFragment();
  for (const part of String(text).split(/(`[^`]+`|\*\*[^*]+\*\*)/)) {
    if (!part) continue;
    if (part.startsWith('`') && part.endsWith('`') && part.length > 1) fragment.append(element('code', part.slice(1, -1)));
    else if (part.startsWith('**') && part.endsWith('**') && part.length > 4) fragment.append(element('strong', part.slice(2, -2)));
    else fragment.append(part);
  }
  return fragment;
}

function paragraphs(text, className) {
  return String(text).split('\n').filter(line => line.trim()).map(line => element('p', fmt(line), className));
}

function size(bytes) {
  if (bytes < 1024 * 1024) return kilobytes(bytes);
  return (bytes / 1024 / 1024).toLocaleString('it-IT', { maximumFractionDigits: 1 }) + ' MB';
}

function kilobytes(bytes) {
  return (bytes / 1024).toFixed(1).replace('.', ',') + ' KB';
}

function plural(count, one, many) { return count + ' ' + (count === 1 ? one : many); }

function renderTitle() {
  const name = phase();
  const turn = $('#turn');
  turn.dataset.state = name;
  setText(turn, STAGES[name][0]);
  if (!view) return;
  setText($('#phase-title'), view.phase.title || '');
  setText($('#round-label'), view.round);
  document.title = 'lavagna · ' + (view.phase.title || 'round ' + view.phase.round);
}

function seen(q) { return record.seen[q.id] === q.version; }

function newReply(id) { return agentCount(id) > (record.heard[id] || 0); }

function messageCount(id) { return threadEntries(id).length; }

function renderRail() {
  if (!view) return;
  const rail = $('#rail');
  const focusedTarget = rail.contains(document.activeElement) ? document.activeElement.dataset.target : null;
  const groups = [overviewCard()];
  const current = view.phase.round;
  for (let n = 1; n <= current; n++) groups.push(roundGroup(n, current));
  const planned = questions().filter(q => q.status === 'planned');
  if (planned.length) groups.push(plannedGroup(current + 1, planned));
  groups.push(legend());
  rail.replaceChildren(...groups);
  if (focusedTarget) {
    const next = [...rail.querySelectorAll('.card')].find(card => card.dataset.target === focusedTarget);
    if (next) next.focus({ preventScroll: true });
  }
}

function overviewCard() {
  const card = button(undefined, 'card card-overview');
  card.dataset.target = OVERVIEW;
  card.title = 'Panoramica e decisioni prese';
  if (active === OVERVIEW) card.setAttribute('aria-current', 'true');
  card.append(element('span', undefined, 'card-n card-icon'), element('span', 'Panoramica e decisioni prese', 'card-title'));
  const meta = element('span', undefined, 'card-meta');
  if (newReply(OVERVIEW)) meta.append(dot());
  const count = messageCount(OVERVIEW);
  if (count) meta.append(element('span', String(count), 'card-messages'));
  meta.append(element('span', String(view.phase.decisions.filter(d => !d.struck).length), 'mark mark-done'));
  card.append(meta);
  card.addEventListener('click', () => show(OVERVIEW));
  return card;
}

function dot() {
  const node = element('span', undefined, 'card-new');
  node.title = 'nuova risposta';
  return node;
}

function roundGroup(n, current) {
  const group = element('section', undefined, 'round round-' + (n === current ? 'current' : 'closed'));
  const head = element('div', undefined, 'round-head');
  head.append(element('span', 'Round ' + n), element('span', n === current ? 'current' : 'chiuso', 'round-state'));
  group.append(head);
  for (const q of questions()) {
    if (q.status !== 'planned' && q.round === n) group.append(card(q));
    (q.marks || []).forEach((mark, i) => {
      if (mark.round !== n || q.round === n) return;
      const target = q.marks[i + 1] ? q.marks[i + 1].round : q.round;
      group.append(ghost(q, mark.mark, target === current ? 'corrente' : target));
    });
  }
  return group;
}

function card(q) {
  const node = button(undefined, 'card');
  node.dataset.target = q.id;
  node.title = number(q.id) + ' · ' + q.title;
  if (active === q.id) node.setAttribute('aria-current', 'true');
  if (!seen(q)) node.classList.add('unseen');
  node.append(element('span', number(q.id), 'card-n'), element('span', q.title, 'card-title'));
  const meta = element('span', undefined, 'card-meta');
  if (q.status === 'open' && (q.marks || []).some(m => m.mark === 'reopened')) meta.append(element('span', 'riaperta', 'card-chip'));
  if (newReply(q.id)) meta.append(dot());
  const count = messageCount(q.id);
  if (count) meta.append(element('span', String(count), 'card-messages'));
  const answer = answerOf(q);
  if (q.status === 'settled') {
    meta.append(element('span', '✓ ' + key(q, answer), 'mark mark-done'));
  } else if (key(q, answer)) {
    meta.append(element('span', key(q, answer), 'mark ' + (stagedChoice(q) ? 'mark-staged' : 'mark-sent')));
  } else if (!seen(q)) {
    meta.append(element('span', undefined, 'mark mark-unseen'));
  }
  node.append(meta);
  node.addEventListener('click', () => show(q.id));
  return node;
}

function ghost(q, mark, target) {
  const node = element('div', undefined, 'card card-ghost');
  node.dataset.ghost = q.id;
  const where = target === 'corrente' ? 'nel round corrente' : 'nel round ' + target;
  node.append(element('span', number(q.id), 'card-n'), element('span', q.title, 'card-title'),
    element('span', (mark === 'reopened' ? 'riaperta ' : 'spostata ') + where, 'card-meta card-moved'));
  return node;
}

function plannedGroup(n, planned) {
  const group = element('section', undefined, 'round round-planned');
  const head = element('div', undefined, 'round-head');
  head.append(element('span', 'Round ' + n), element('span', 'previsto', 'round-state'));
  group.append(head);
  for (const q of planned) {
    const node = element('div', undefined, 'card card-locked');
    node.dataset.planned = q.id;
    node.append(element('span', number(q.id), 'card-n'), element('span', q.title, 'card-title'));
    const meta = element('span', undefined, 'card-meta');
    if (q.after && q.after.length) meta.append(element('span', 'dopo ' + q.after.map(number).join(', '), 'card-after'));
    node.append(meta);
    group.append(node);
  }
  group.append(element('p', 'Previsto dall’albero delle decisioni: può cambiare.', 'round-note'));
  return group;
}

function legend() {
  const node = element('div', undefined, 'legend');
  node.append(
    element('span', undefined, 'mark mark-unseen'), element('span', 'da vedere'),
    element('span', 'A', 'mark mark-staged'), element('span', 'scelta in bozza'),
    element('span', 'A', 'mark mark-sent'), element('span', 'scelta inviata'),
    element('span', '✓', 'mark mark-done'), element('span', 'decisa'),
    element('span', undefined, 'card-new'), element('span', 'nuova risposta'),
  );
  return node;
}

function defaultActive() {
  const current = questions().find(q => q.status !== 'planned' && q.round === view.phase.round);
  return current ? current.id : OVERVIEW;
}

function show(id) {
  if (id === active) return;
  active = id;
  record.active = id;
  composer.value = draftOf(id).composer;
  setText($('#composer-status'), '');
  imageRefusal = '';
  refreshViews();
  $('#center').scrollTop = 0;
}

function refreshViews() {
  markRead();
  renderRail();
  renderCenter();
  renderDiscussion();
  updateFooter();
  renderTitle();
}

function markRead() {
  if (active !== OVERVIEW) {
    const q = question(active);
    if (q) record.seen[q.id] = q.version;
  }
  if (!threadHidden()) record.heard[active] = agentCount(active);
  save();
}

function renderCenter() {
  const head = $('#question-head');
  const frameArea = $('#frame-area');
  const decideArea = $('#decide-area');
  const q = active === OVERVIEW ? null : question(active);
  const signature = JSON.stringify(q ? [q.id, q.version, q.status, q.round, q.after, view.phase.round] : [OVERVIEW, view.phase.title, view.phase.decisions]);
  const frameSignature = q ? JSON.stringify([q.id, q.version]) : '';
  if (frameSignature !== frameKey) {
    frameKey = frameSignature;
    destroyFrame();
    if (q && q.frame) mountFrame(q, frameArea);
  }
  if (signature === centerKey) {
    if (q) updateDecide(q);
    return;
  }
  centerKey = signature;
  if (!q) {
    head.replaceChildren(...overview());
    decideArea.replaceChildren();
    return;
  }
  const eyebrow = element('p', number(q.id) + ' · round ' + q.round + (q.after && q.after.length ? ' · dopo ' + q.after.map(number).join(', ') : ''), 'eyebrow');
  eyebrow.append(element('span', state(q), 'state state-' + (answerable(q) ? 'current' : 'closed')));
  const nodes = [eyebrow, element('h1', q.title, 'question-title'), ...paragraphs(q.lead || '', 'lead')];
  if (q.status === 'settled') {
    nodes.push(element('p', q.round < view.phase.round
      ? 'Round chiuso. Puoi rileggerla e commentarla a destra: il commento parte col prossimo invio e l’agente decide se riaprirla.'
      : 'Decisa in questo round. Puoi commentarla a destra: l’agente decide se riaprirla.', 'banner'));
  }
  head.replaceChildren(...nodes);
  decideArea.replaceChildren(decide(q));
  updateDecide(q);
}

function state(q) {
  if (q.status === 'settled') return q.round < view.phase.round ? 'chiuso · deciso ' + key(q, ledgerAnswer(q)) : 'deciso ' + key(q, ledgerAnswer(q));
  if ((q.marks || []).some(m => m.mark === 'reopened')) return 'riaperta';
  return 'current';
}

function overview() {
  const nodes = [element('p', 'Panoramica', 'eyebrow'), element('h1', view.phase.title || 'Panoramica', 'question-title'),
    element('p', 'Le decisioni prese stanno qui, in tabella. Il recap finale usa la stessa tabella.', 'lead')];
  const rows = view.phase.decisions;
  if (!rows.length) {
    nodes.push(element('p', 'Ancora nessuna decisione presa.', 'empty'));
    return nodes;
  }
  const table = element('table', undefined, 'decisions');
  const head = element('tr');
  for (const name of ['Domanda', 'Decisione', 'Round', 'Perché', 'Scartate']) head.append(element('th', name));
  const thead = element('thead');
  thead.append(head);
  const body = element('tbody');
  for (const row of rows) {
    const tr = element('tr', undefined, row.struck ? 'struck' : '');
    for (const text of [number(row.question) + ' · ' + row.title, row.decision, 'r' + row.round, row.why || '', (row.rejected || []).join(', ')]) {
      tr.append(element('td', fmt(text)));
    }
    body.append(tr);
  }
  table.append(thead, body);
  const wrap = element('div', undefined, 'table recap');
  wrap.append(table);
  nodes.push(wrap);
  return nodes;
}

function decide(q) {
  const section = element('section', undefined, 'decide');
  section.id = 'decide';
  const head = element('header', undefined, 'decide-head');
  head.append(element('span', '03', 'chapter-index'), element('span', 'Decidere', 'chapter-name'),
    element('span', answerable(q) ? 'scegli o scrivi la tua' : 'deciso', 'chapter-purpose'));
  const list = element('div', undefined, 'options');
  list.setAttribute('role', 'group');
  list.setAttribute('aria-label', q.title);
  q.options.forEach((o, i) => {
    const option = button(undefined, 'option' + (o.recommended ? ' recommended' : ''));
    option.dataset.option = o.id;
    option.append(element('span', String.fromCharCode(65 + i), 'option-key'));
    const body = element('span', undefined, 'option-body');
    if (o.recommended) body.append(element('span', 'Consigliata', 'option-recommended'));
    body.append(element('span', fmt(o.label), 'option-label'));
    if (o.detail) body.append(element('span', fmt(o.detail), 'option-detail'));
    option.append(body);
    option.addEventListener('click', () => choose(q.id, o.id));
    list.append(option);
  });
  const answer = answerOf(q);
  if (answerable(q)) {
    const free = element('label', undefined, 'option option-free');
    const text = element('textarea');
    text.id = 'free-text';
    text.rows = 2;
    text.placeholder = 'Inserisci la tua risposta se nessuna opzione ti convince';
    text.setAttribute('aria-label', 'Risposta libera');
    const draft = peek(q.id);
    text.value = draft && draft.free !== undefined ? draft.free : answer.text || '';
    text.addEventListener('input', () => typeFree(q.id, text.value));
    free.append(element('span', '✎', 'option-key'), text);
    list.append(free);
  } else if (answer.text) {
    const free = element('div', undefined, 'option option-free on');
    free.append(element('span', '✎', 'option-key'), element('span', answer.text, 'option-label'));
    list.append(free);
  }
  section.append(head, list);
  if (q.reason) {
    const reason = element('p', undefined, 'reason');
    const recommended = q.options.findIndex(o => o.recommended);
    if (recommended !== -1) reason.append(element('strong', 'Perché ' + String.fromCharCode(65 + recommended) + '. '));
    reason.append(fmt(q.reason));
    section.append(reason);
  }
  return section;
}

function updateDecide(q) {
  const answer = answerOf(q);
  const editable = answerable(q) && !frozen();
  for (const option of document.querySelectorAll('#decide .option[data-option]')) {
    const on = answer.choice === option.dataset.option;
    option.classList.toggle('on', on);
    option.setAttribute('aria-pressed', String(on));
    option.disabled = !editable;
  }
  const text = $('#free-text');
  if (text) {
    text.readOnly = !editable;
    text.closest('.option').classList.toggle('on', !answer.choice && Boolean(answer.text && answer.text.trim()));
  }
  sendOption();
}

function choose(id, option) {
  const q = question(id);
  if (!q || !answerable(q) || frozen()) return;
  const draft = draftOf(id);
  draft.answer = answerOf(q).choice === option ? {} : { choice: option, key: key(q, { choice: option }) };
  changed();
  updateDecide(q);
}

function typeFree(id, value) {
  const q = question(id);
  if (!q || !answerable(q) || frozen()) return;
  const draft = draftOf(id);
  const was = Boolean(answerOf(q).text && answerOf(q).text.trim()) || Boolean(answerOf(q).choice);
  draft.free = value;
  draft.answer = value.trim() ? { text: value } : {};
  const now = Boolean(value.trim());
  changed(was !== now);
  updateDecide(q);
}

function mountFrame(q, area) {
  const frame = element('iframe', undefined, 'content-frame');
  frame.id = 'content';
  frame.title = 'Contenuto della domanda';
  frame.setAttribute('sandbox', 'allow-scripts');
  content = { id: q.id, frame, ready: false };
  area.append(frame);
  if (live) {
    frame.src = q.frame;
    return;
  }
  track(snapshot(q)).then(url => {
    if (!content || content.frame !== frame) {
      URL.revokeObjectURL(url);
      return;
    }
    snapshotURL = url;
    frame.src = url;
  }, () => {
    if (content && content.frame === frame) frame.src = q.frame;
  });
}

function destroyFrame() {
  if (expanded) expand(false);
  $('#frame-area').replaceChildren();
  content = null;
  lastOptionSent = '';
  if (snapshotURL) URL.revokeObjectURL(snapshotURL);
  snapshotURL = null;
}

function sendOption() {
  if (!content || !content.ready || !content.frame.contentWindow) return;
  const q = question(content.id);
  if (!q) return;
  const answer = answerOf(q);
  const option = answer.choice || null;
  const free = !option && Boolean(answer.text && answer.text.trim());
  const sig = content.id + '\0' + (option || '') + '\0' + free;
  if (sig === lastOptionSent) return;
  lastOptionSent = sig;
  content.frame.contentWindow.postMessage({ lavagna: 'option', option, free }, '*');
}

function fromFrame(event) {
  if (!content || event.source !== content.frame.contentWindow) return;
  const data = event.data;
  if (!data || typeof data !== 'object') return;
  if (data.lavagna === 'expand' && (data.active !== true || frameGesture())) expand(data.active === true);
  if (data.lavagna !== 'layout') return;
  const height = Number(data.height);
  if (Number.isFinite(height) && height >= 0) content.frame.style.height = Math.min(Math.ceil(height), MAX_FRAME_HEIGHT) + 'px';
  if (!content.ready) {
    content.ready = true;
    sendOption();
  }
}

function frameGesture() {
  return document.activeElement === content.frame && (!navigator.userActivation || navigator.userActivation.isActive);
}

function expand(active) {
  const page = $('#page');
  expanded = active && Boolean(content);
  if (expanded) page.dataset.expanded = PHONE.matches ? 'native' : 'fit';
  else delete page.dataset.expanded;
  if (expanded) setText($('#expand-label'), label(content.id) + ' · schermata a grandezza reale');
  if (expanded && sheet) toggleSheet();
  if (!content || !content.frame.contentWindow) return;
  void page.offsetWidth;
  content.frame.contentWindow.postMessage({ lavagna: 'expanded', active: expanded, native: page.dataset.expanded === 'native' }, '*');
}

async function cacheQuestion(cache, q) {
  await Promise.all((q.resources || []).map(async path => {
    const url = new URL(path, location.origin).href;
    if (await cache.match(url)) return;
    const response = await fetch(url);
    if (!response.ok) throw new Error('Question resource unavailable');
    await cache.put(url, response);
  }));
}

async function cacheView(next) {
  const cache = await caches.open(CACHE_NAME);
  if (next !== view || closed) return;
  await cache.put(VIEW_URL, new Response(JSON.stringify(next), { headers: { 'Content-Type': 'application/json' } }));
  const keep = new Set();
  await Promise.all(next.phase.questions.map(q => {
    for (const path of q.resources || []) keep.add(new URL(path, location.origin).href);
    return q.frame ? cacheQuestion(cache, q).catch(() => { }) : null;
  }));
  if (next !== view || closed) return;
  const keys = await cache.keys().catch(() => []);
  if (next !== view || closed) return;
  await Promise.all(keys.map(req => {
    const u = new URL(req.url);
    if (u.pathname.startsWith('/f/') && !keep.has(req.url)) return cache.delete(req);
    return null;
  }));
}

async function cachedView() {
  try {
    const response = await caches.match(VIEW_URL, { cacheName: CACHE_NAME });
    return response ? await response.json() : null;
  } catch {
    return null;
  }
}

function dataURL(blob) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result);
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
  });
}

async function snapshot(q) {
  const cache = await caches.open(CACHE_NAME);
  const resources = new Map();
  for (const path of q.resources || []) {
    const url = new URL(path, location.origin).href;
    const response = await cache.match(url);
    if (!response) throw new Error('Question resource not cached');
    resources.set(url, response);
  }
  const frameURL = new URL(q.frame, location.origin).href;
  const encoded = new Map();
  const scripts = new Map();
  for (const [url, response] of resources) {
    const ctype = response.headers.get('Content-Type') || '';
    if (ctype.startsWith('text/css') || url === frameURL) continue;
    const blob = await response.clone().blob();
    encoded.set(url, await dataURL(blob));
    if (ctype.startsWith('text/javascript')) {
      const digest = await crypto.subtle.digest('SHA-256', await blob.arrayBuffer());
      scripts.set(url, 'sha256-' + btoa(String.fromCharCode(...new Uint8Array(digest))));
    }
  }
  for (const [url, response] of resources) {
    const ctype = response.headers.get('Content-Type') || '';
    if (!ctype.startsWith('text/css')) continue;
    const css = (await response.clone().text()).replace(/url\(\s*(?:"([^"]*)"|'([^']*)'|([^)]*?))\s*\)/g, (match, doubleQuoted, singleQuoted, unquoted) => {
      const ref = doubleQuoted ?? singleQuoted ?? unquoted;
      let resolved;
      try { resolved = new URL(ref, url).href; } catch { return match; }
      const data = encoded.get(resolved);
      return data ? 'url("' + data + '")' : match;
    });
    encoded.set(url, await dataURL(new Blob([css], { type: 'text/css' })));
  }
  const response = resources.get(frameURL);
  const doc = new DOMParser().parseFromString(await response.clone().text(), 'text/html');
  for (const node of doc.querySelectorAll('[src], [href]')) {
    for (const attr of ['src', 'href']) {
      if (!node.hasAttribute(attr)) continue;
      let resource;
      try { resource = new URL(node.getAttribute(attr), frameURL).href; } catch { continue; }
      const data = encoded.get(resource);
      if (data) node.setAttribute(attr, data);
      if (node.tagName === 'SCRIPT' && scripts.has(resource)) node.setAttribute('integrity', scripts.get(resource));
    }
  }
  const policy = doc.createElement('meta');
  policy.httpEquiv = 'Content-Security-Policy';
  policy.content = (response.headers.get('Content-Security-Policy') || '')
    .replace(/(?:sandbox|frame-ancestors)[^;]*;?\s*/g, '')
    .replace("script-src 'self'", 'script-src ' + [...scripts.values()].map(hash => "'" + hash + "'").join(' '))
    .replace("style-src 'self'", "style-src 'self' data:")
    .replace("font-src 'self'", "font-src 'self' data:");
  doc.head.prepend(policy);
  return URL.createObjectURL(new Blob(['<!doctype html>' + doc.documentElement.outerHTML], { type: 'text/html' }));
}

function threadEntries(id) {
  const entries = serverThread(id).map(m => ({ kind: m.author === 'agent' ? 'agent' : 'user', text: m.text || '', images: (m.images || []).map(image => ({ id: image })) }));
  const notes = peek(id) ? peek(id).notes || [] : [];
  for (const text of notes) entries.push({ kind: 'note', text, images: [] });
  const batch = record.batch;
  const sent = batch && (id === OVERVIEW ? batch.overview : batch.questions[id]);
  if (sent) {
    for (const text of sent.messages || []) entries.push({ kind: 'user', text, images: [] });
    if (sent.images && sent.images.length) entries.push({ kind: 'user', text: '', images: sent.images });
  }
  const draft = peek(id);
  if (draft) {
    draft.messages.forEach((m, index) => entries.push({ kind: 'staged', text: m.text, images: [], index }));
    draft.images.forEach((image, index) => entries.push({ kind: 'staged', text: '', images: [image], image: index }));
  }
  return entries;
}

function renderDiscussion() {
  const id = active;
  const title = id === OVERVIEW ? 'Panoramica · commenti generali' : number(id) + ' · ' + question(id).title;
  setText($('#discussion-title'), title);
  composer.placeholder = id === OVERVIEW ? 'Commento generale…' : 'Approfondisci ' + label(id) + '…';
  const entries = threadEntries(id);
  setText($('#discussion-count'), plural(entries.length, 'messaggio', 'messaggi'));
  setText($('#sheet-toggle'), sheet ? 'Chiudi discussione' : 'Discussione' + (entries.length ? ' ' + entries.length : ''));
  const strip = 'Discussione' + (entries.length ? ' · ' + entries.length : '');
  setText($('#discussion-toggle-label'), strip);
  const unheard = newReply(id);
  $('#discussion-new').hidden = !unheard;
  $('#discussion-toggle').setAttribute('aria-label', collapsed ? strip + (unheard ? ' · nuova risposta' : '') : 'Chiudi discussione');
  const signature = JSON.stringify([id, entries, frozen()]);
  if (signature !== threadKey) {
    threadKey = signature;
    const list = $('#thread');
    if (!entries.length) {
      list.replaceChildren(element('li', id === OVERVIEW
        ? 'Nessun commento generale. Scrivi qui ciò che non riguarda una sola domanda.'
        : 'Nessun messaggio. Un dubbio scritto qui resta legato a ' + label(id) + '.', 'empty'));
    } else {
      list.replaceChildren(...entries.map(entry => message(id, entry)));
    }
    list.scrollTop = list.scrollHeight;
  }
  updateComposer();
}

function message(id, entry) {
  const item = element('li', undefined, 'message message-' + entry.kind);
  const who = element('p', { agent: 'Agente', staged: 'Tu · in bozza', note: 'lavagna', user: 'Tu' }[entry.kind], 'message-who');
  if (entry.kind === 'staged') {
    const remove = button('×', 'unstage');
    remove.setAttribute('aria-label', 'Rimuovi dalla bozza');
    remove.disabled = frozen();
    remove.addEventListener('click', () => unstage(id, entry));
    who.append(remove);
  }
  item.append(who);
  if (entry.text) item.append(element('p', entry.kind === 'agent' ? fmt(entry.text) : entry.text, 'message-text'));
  for (const image of entry.images) {
    const preview = element('img', undefined, 'message-image');
    preview.src = 'images/' + image.id;
    preview.alt = 'Screenshot';
    item.append(preview);
    if (image.bytes) item.append(element('span', 'Screenshot · ' + size(image.bytes), 'message-meta'));
  }
  return item;
}

function unstage(id, entry) {
  if (frozen()) return;
  const draft = draftOf(id);
  if (entry.index !== undefined) draft.messages.splice(entry.index, 1);
  if (entry.image !== undefined) draft.images.splice(entry.image, 1);
  imageRefusal = '';
  changed();
  renderDiscussion();
}

function toggleSheet() {
  sheet = !sheet;
  $('#page').toggleAttribute('data-sheet', sheet);
  $('#sheet-toggle').setAttribute('aria-expanded', String(sheet));
  refreshViews();
}

function threadHidden() { return (collapsed && WIDE.matches) || (!sheet && PHONE.matches); }

function toggleCollapsed() {
  collapsed = !collapsed;
  $('#page').toggleAttribute('data-collapsed', collapsed);
  $('#discussion-toggle').setAttribute('aria-expanded', String(!collapsed));
  refreshViews();
}

function updateComposer() {
  composer.readOnly = frozen();
  $('#stage-message').disabled = frozen() || !composer.value.trim();
  setText($('#composer-refusal'), imageRefusal);
}

function stageMessage() {
  const text = composer.value.trim();
  if (!text || frozen()) return;
  const draft = draftOf(active);
  draft.messages.push({ text });
  draft.composer = '';
  composer.value = '';
  setText($('#composer-status'), 'Messaggio in bozza. Parte con Send to Agent.');
  changed();
  renderDiscussion();
  composer.focus();
}

function imageProblem(files) {
  const total = imageCount() + uploading + files.length;
  if (total > view.imageLimit) return `Al massimo ${view.imageLimit} screenshot per invio: con questi sarebbero ${total}. Nessuno è stato aggiunto.`;
  const large = files.find(file => file.size > view.imageBytes);
  if (large) return `«${large.name}» supera ${size(view.imageBytes)}. Nessuno screenshot è stato aggiunto.`;
  return '';
}

async function upload(file) {
  const response = await fetch('images', {
    method: 'POST',
    headers: { 'Content-Type': 'application/octet-stream', 'Lavagna-Round': view.round, 'Lavagna-Token': view.token },
    body: file,
  }).catch(() => { throw new Error('lavagna non risponde'); });
  const body = await response.json().catch(() => ({}));
  if (response.status === 415) throw new Error(`«${file.name}» non è un’immagine PNG, JPEG, WebP o GIF`);
  if (response.status !== 201) throw new Error(body.error || String(response.status));
  return { id: body.image, bytes: file.size };
}

async function attach(files) {
  if (!view || frozen()) return;
  if (sentThisCall() || view.paused) {
    imageRefusal = 'Attendi il prossimo round prima di allegare screenshot.';
    updateComposer();
    return;
  }
  imageRefusal = imageProblem(files);
  if (imageRefusal) {
    updateComposer();
    return;
  }
  const target = active;
  uploading += files.length;
  setText($('#composer-status'), 'Caricamento degli screenshot…');
  updateFooter();
  const added = [];
  let problem = '';
  try {
    for (const file of files) added.push(await upload(file));
  } catch (error) {
    problem = error.message.replace(/\.+$/, '') + '. Nessuno screenshot è stato aggiunto.';
  } finally {
    uploading -= files.length;
  }
  if (closed) return;
  imageRefusal = problem;
  if (!problem) draftOf(target).images.push(...added);
  setText($('#composer-status'), problem ? '' : plural(added.length, 'screenshot in bozza', 'screenshot in bozza') + '. Partono con Send to Agent.');
  changed();
  renderDiscussion();
}

function carriesFiles(event) {
  return event.dataTransfer && event.dataTransfer.types.includes('Files');
}

function summary(items) {
  if (!items.length) return 'Niente in bozza';
  const parts = items.map(item => item.kind === 'choice' ? label(item.id) + ' → ' + item.key
    : label(item.id) + ' +' + item.count + (item.kind === 'msg' ? ' msg' : ' screenshot'));
  return stagedCount(items) + ' in bozza · ' + parts.slice(0, 4).join(' · ') + (parts.length > 4 ? ' · +' + (parts.length - 4) : '');
}

function hasSendablePayload() {
  if (!view) return false;
  if (stagedMessages(record.overview).length || record.overview.images.length) return true;
  for (const q of questions()) {
    if (answerable(q)) {
      const answer = answerOf(q);
      if (answer.choice || (answer.text && answer.text.trim())) return true;
    }
    const draft = peek(q.id);
    if (draft && (stagedMessages(draft).length || draft.images.length)) return true;
  }
  return false;
}

function sendBlocker(items, over) {
  if (!live || frozen() || inactive || view.paused || sentThisCall()) return true;
  return uploading > 0 || over || stagedCount(items) === 0 || !hasSendablePayload();
}

function updateFooter() {
  renderTitle();
  if (!view) return;
  const items = staged();
  const count = stagedCount(items);
  const name = phase();
  const sentence = STAGES[name][1];
  const bytes = textBytes();
  const over = bytes > view.limit;
  let text = sentence === null ? summary(items) : sentence;
  if (sentence && draftUnwitnessed(name)) text += ' · ' + TEXT.unwitnessed;
  if (sentence && count) text += ' · ' + count + ' in bozza';
  if (refusal) text = refusal;
  const line = $('#summary');
  setText(line, text);
  line.dataset.state = refusal ? 'refused' : sentence === null ? (count ? 'draft' : '') : name;
  const counter = $('#counter');
  counter.hidden = bytes < view.limit * COUNTER_FROM;
  counter.classList.toggle('over', over);
  setText(counter, over
    ? `${kilobytes(bytes)} di ${kilobytes(view.limit)}: il testo supera il limite. Accorcia i messaggi per inviare; nulla viene tagliato.`
    : `${kilobytes(bytes)} di ${kilobytes(view.limit)} disponibili per il testo`);
  const send = $('#send');
  send.disabled = sendBlocker(items, over);
  $('#copy-draft').hidden = !detached;
  const badge = $('#send-count');
  badge.hidden = !count;
  setText(badge, String(count));
  updateComposer();
}

function draftUnwitnessed(name) {
  const d = delivery();
  return d && d.unwitnessed && DEGRADED.includes(name);
}

function draftText() {
  const parts = [];
  const section = (title, lines) => {
    if (lines.length) parts.push(title + '\n' + lines.join('\n'));
  };
  for (const q of questions()) {
    const lines = [];
    if (stagedChoice(q)) {
      const answer = answerOf(q);
      const option = q.options.find(o => o.id === answer.choice);
      if (option) lines.push('Scelta ' + key(q, answer) + ': ' + option.label);
      else if (answer.text && answer.text.trim()) lines.push('Risposta: ' + answer.text.trim());
    }
    const draft = peek(q.id);
    if (draft) lines.push(...stagedMessages(draft));
    section(number(q.id) + ' · ' + q.title, lines);
  }
  section('Panoramica', stagedMessages(record.overview));
  return parts.join('\n\n');
}

async function copyText(text, control) {
  try {
    await navigator.clipboard.writeText(text);
    setText(control, 'Copiata');
  } catch {
    setText(control, 'Copia non riuscita');
  }
}

function newSubmission() {
  const bytes = crypto.getRandomValues(new Uint8Array(12));
  return 's-' + Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('');
}

function batch() {
  const wire = { questions: {}, overview: {} };
  const shown = { questions: {}, overview: {} };
  const collect = (id, q) => {
    const entry = {};
    if (q && answerable(q)) {
      const answer = answerOf(q);
      if (answer.choice) entry.choice = answer.choice;
      else if (answer.text && answer.text.trim()) entry.answer = answer.text.trim();
    }
    const draft = peek(id);
    const messages = draft ? stagedMessages(draft) : [];
    const images = draft ? draft.images.map(image => ({ ...image })) : [];
    if (messages.length) entry.messages = messages;
    const out = { ...entry };
    if (images.length) {
      out.images = images.map(image => image.id);
      entry.images = images;
    }
    return [out, entry];
  };
  for (const q of questions()) {
    const [out, entry] = collect(q.id, q);
    if (Object.keys(out).length) {
      wire.questions[q.id] = out;
      shown.questions[q.id] = entry;
    }
  }
  [wire.overview, shown.overview] = collect(OVERVIEW, null);
  return { wire, shown };
}

function clearSent() {
  for (const id in record.questions) {
    const draft = record.questions[id];
    draft.messages = [];
    draft.images = [];
    draft.composer = '';
    draft.notes = [];
    delete draft.answer;
    delete draft.free;
  }
  record.overview = thread();
  composer.value = '';
  setText($('#composer-status'), '');
}

async function send() {
  if (!view || $('#send').disabled) return;
  const { wire, shown } = batch();
  const submission = record.submission || newSubmission();
  record.submission = submission;
  record.delivery = { call: view.call, submission, stage: '', unwitnessed: false };
  sending = true;
  refusal = '';
  save();
  refreshViews();
  try {
    const response = await fetch('send', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ round: view.round, token: view.token, submission, ...wire }),
    });
    const body = await response.json().catch(() => ({}));
    if (closed) return;
    if (response.status === 202 || response.status === 200) {
      record.batch = { submission, ...shown };
      clearSent();
      advance({ stage: 'accepted', ...body });
      noteAccepted();
      record.submission = null;
    } else if (response.status === 409) {
      inactive = true;
      refusal = body.error || String(response.status);
      record.delivery = null;
    } else {
      refusal = 'Invio rifiutato da lavagna: ' + String(body.error || response.status).replace(/\.+$/, '') + '. La bozza è conservata.';
      record.delivery = null;
    }
  } catch {
    if (!closed) {
      refusal = 'Invio non riuscito: lavagna non risponde. La bozza è conservata.';
      record.delivery = null;
    }
  } finally {
    if (!closed) {
      sending = false;
      if (!live) markUncertain();
      save();
      refreshViews();
    }
  }
}

function ensureActive(advanced = false) {
  const q = active === OVERVIEW ? null : question(active);
  if (!advanced && (active === OVERVIEW || q && q.status !== 'planned')) return;
  active = defaultActive();
  record.active = active;
  composer.value = draftOf(active).composer;
  $('#center').scrollTop = 0;
}

function reloadForBuild(build) {
  if (!build) return false;
  if (build === BUILD) {
    try { sessionStorage.removeItem(RELOAD_KEY); } catch { }
    return false;
  }
  try {
    if (sessionStorage.getItem(RELOAD_KEY) === build) return false;
    sessionStorage.setItem(RELOAD_KEY, build);
  } catch {
    return false;
  }
  leaving = true;
  location.reload();
  return true;
}

function apply(next) {
  if (closed) return;
  const prev = view;
  view = next;
  if (!record) {
    const found = stored();
    record = found.record || blank();
    if (found.unreadable !== undefined) {
      salvaged = salvage(found.unreadable);
      try { localStorage.removeItem(RECORD_KEY); } catch { }
    }
    active = record.active;
    if (active) composer.value = draftOf(active).composer;
  }
  reconcile(prev);
  ensureActive(prev && prev.phase.round !== view.phase.round);
  $('#salvage').hidden = !salvaged;
  if (live) track(cacheView(next)).catch(() => { });
  $('#waiting').hidden = true;
  $('#closed').hidden = true;
  $('#page').dataset.state = 'ready';
  for (const id of ['#rail', '#discussion', '#footer']) $(id).hidden = false;
  refreshViews();
}

function adopt() {
  const saved = stored();
  const next = saved.record;
  if (!view || !next || callNumber(next.call) > callNumber(view.call)) return;
  lastSavedRaw = saved.raw;
  record = next;
  reconcile(view);
  ensureActive();
  const text = $('#free-text');
  const q = active === OVERVIEW ? null : question(active);
  if (text && q) {
    const draft = peek(q.id);
    const want = draft && draft.free !== undefined ? draft.free : answerOf(q).text || '';
    if (text.value !== want) text.value = want;
  }
  const wantComp = draftOf(active).composer;
  if (composer.value !== wantComp) composer.value = wantComp;
  refreshViews();
}

function drainWorker(worker) {
  return new Promise((resolve, reject) => {
    const channel = new MessageChannel();
    const finish = error => {
      clearTimeout(timer);
      channel.port1.close();
      if (error) reject(error); else resolve();
    };
    const timer = setTimeout(() => finish(new Error('Worker cleanup unconfirmed')), 1500);
    channel.port1.onmessage = () => finish();
    worker.postMessage({ lavagna: 'close' }, [channel.port2]);
  });
}

async function forget() {
  await Promise.allSettled([...renders]);
  if (swRegistration) await swRegistration.catch(() => null);
  let clean = true;
  try { localStorage.removeItem(RECORD_KEY); lastSavedRaw = null; } catch { clean = false; }
  try { sessionStorage.removeItem(RELOAD_KEY); } catch { }
  try {
    const registration = await navigator.serviceWorker.getRegistration();
    if (registration) {
      const workers = new Set([registration.installing, registration.waiting, registration.active].filter(Boolean));
      const drained = await Promise.allSettled([...workers].map(drainWorker));
      if (drained.some(result => result.status === 'rejected')) clean = false;
      await registration.unregister();
    }
    await caches.delete(CACHE_NAME);
  } catch { clean = false; }
  return clean;
}

async function showClosed(token) {
  if (closed) return;
  closed = true;
  live = false;
  leaving = true;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  if (eventSource) {
    eventSource.close();
    eventSource = null;
  }
  view = null;
  record = null;
  destroyFrame();
  centerKey = '';
  frameKey = '';
  threadKey = '';
  $('#question').hidden = true;
  $('#thread').replaceChildren();
  composer.value = '';
  for (const id of ['#rail', '#discussion', '#footer', '#waiting', '#salvage']) $(id).hidden = true;
  $('#closed').hidden = false;
  $('#page').dataset.state = 'closed';
  setText($('#phase-title'), '');
  setText($('#round-label'), '');
  renderTitle();
  if (await forget()) {
    try {
      await fetch(new URL('close-ack', location.href), {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token }),
      });
    } catch { }
  }
}

function connect() {
  if (closed) return;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  if (eventSource) {
    eventSource.close();
    eventSource = null;
  }
  const source = new EventSource('events');
  eventSource = source;
  source.addEventListener('round', event => {
    if (closed || source !== eventSource) return;
    retryDelay = RETRY_MS;
    const next = JSON.parse(event.data);
    if (reloadForBuild(next.build)) return;
    live = true;
    apply(next);
    noteAccepted();
  });
  source.addEventListener('paused', () => {
    if (!view || source !== eventSource) return;
    view.paused = true;
    updateFooter();
  });
  source.addEventListener('receipt', event => {
    if (source !== eventSource) return;
    const receipt = JSON.parse(event.data);
    const d = delivery();
    if (!d || receipt.submission !== d.submission) return;
    advance(receipt);
    noteAccepted();
    save();
    updateFooter();
  });
  source.addEventListener('closed', event => {
    if (closed || source !== eventSource) return;
    source.close();
    eventSource = null;
    let token;
    try { token = JSON.parse(event.data).token; } catch { return; }
    showClosed(token);
  });
  source.addEventListener('error', () => {
    if (source !== eventSource || leaving) return;
    const was = live;
    live = false;
    if (source.readyState === EventSource.CLOSED) {
      eventSource = null;
      detached = true;
    } else {
      source.close();
      eventSource = null;
      const wait = was ? RETRY_MS : retryDelay;
      retryDelay = Math.min((was ? RETRY_MS : retryDelay) * 2, MAX_RETRY_MS);
      retryTimer = setTimeout(connect, wait);
    }
    if (view && !sending) markUncertain();
    if (view) {
      if (was || detached) refreshViews();
    } else {
      if (detached) {
        setText($('#waiting .notice-lead'), TEXT.detached);
        setText($('#waiting .muted'), 'Riapri la pagina dal link nel terminale.');
      }
      renderTitle();
    }
  });
}

composer.addEventListener('input', () => {
  if (!view) return;
  draftOf(active).composer = composer.value;
  setText($('#composer-status'), '');
  changed(false);
});

composer.addEventListener('paste', event => {
  const files = [...event.clipboardData.files];
  if (!files.length) return;
  event.preventDefault();
  attach(files);
});

$('#stage-message').addEventListener('click', stageMessage);
$('#send').addEventListener('click', send);
$('#sheet-toggle').addEventListener('click', toggleSheet);
$('#discussion-toggle').addEventListener('click', toggleCollapsed);
$('#reduce').addEventListener('click', () => expand(false));
PHONE.addEventListener('change', () => {
  if (expanded) expand(true);
});
WIDE.addEventListener('change', () => {
  if (collapsed) refreshViews();
});
$('#copy-draft').addEventListener('click', () => copyText(draftText(), $('#copy-draft')));
$('#salvage-copy').addEventListener('click', () => copyText(salvaged, $('#salvage-copy')));
$('#salvage-drop').addEventListener('click', () => {
  salvaged = '';
  $('#salvage').hidden = true;
});

document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && expanded) {
    event.preventDefault();
    expand(false);
    return;
  }
  if (event.key !== 'Enter' || !event.ctrlKey || event.metaKey) return;
  event.preventDefault();
  send();
});

const discussion = $('#discussion');
discussion.addEventListener('dragover', event => {
  if (!carriesFiles(event) && !event.dataTransfer.types.includes('text/uri-list')) return;
  event.preventDefault();
  if (threadHidden()) toggleCollapsed();
  event.dataTransfer.dropEffect = frozen() ? 'none' : 'copy';
  discussion.classList.toggle('dropping', !frozen());
});
discussion.addEventListener('dragleave', event => {
  if (!discussion.contains(event.relatedTarget)) discussion.classList.remove('dropping');
});
discussion.addEventListener('drop', event => {
  discussion.classList.remove('dropping');
  const files = [...event.dataTransfer.files];
  if (files.length) {
    event.preventDefault();
    attach(files);
  } else if (event.dataTransfer.types.includes('text/uri-list')) {
    event.preventDefault();
    imageRefusal = 'Link e percorsi non vengono caricati: incolla o trascina l’immagine stessa.';
    updateComposer();
  }
});
for (const type of ['dragover', 'drop']) {
  window.addEventListener(type, event => {
    if (carriesFiles(event) && !discussion.contains(event.target)) event.preventDefault();
  });
}

window.addEventListener('message', fromFrame);
window.addEventListener('beforeunload', () => { leaving = true; });
window.addEventListener('pagehide', () => { leaving = true; });
window.addEventListener('pageshow', event => {
  leaving = closed;
  if (event.persisted && !closed && !live && !detached) {
    retryDelay = RETRY_MS;
    connect();
  }
});
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !closed && !live && !detached) {
    retryDelay = RETRY_MS;
    connect();
  }
});
window.addEventListener('storage', event => {
  if (event.key === RECORD_KEY) adopt();
});

try { swRegistration = navigator.serviceWorker.register('sw.js').catch(() => null); } catch { }
connect();
cachedView().then(cached => {
  if (cached && !view && !closed) apply(cached);
});
