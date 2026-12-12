'use strict';

let gen = null;
let genPoll = 0;
const PREPARE_STYLES = [['', '原画风 · 保留原图比例和笔触'], ['realistic', '写实版 · 自然比例与真实材质'], ['chibi', 'Q 版 · 大头短身与圆润轮廓'], ['anime', '动漫插画版 · 清晰线稿与分层色块']];
const GEN_KIND = { research: '联网查询角色资料', prepare: '原图整理为基准形象', design: '角色与动作方案', rewrite: '文字改写', image: '帧图', video: '动画', process: '重新导出 GIF', clone: '创建音色与四句试听', previews: '生成四句试听', speech: '配音' };
const GEN_PHASE = { waiting_voice: '等待音色就绪', queued: '排队中', submitting: '正在提交', polling: '供应商处理中', downloading: '正在下载', processing: '媒体处理中', succeeded: '待选择', failed: '失败', needs_review: '需要核对', cancelled: '已取消', running: '处理中' };
const GEN_STEPS = [['identity', '角色资料', '联网查证与确认档案'], ['image', '角色形象', '依据档案设计基准图'], ['actions', '三种动画', '提示词、首尾帧与 GIF'], ['voice', '声音与台词', '音色克隆与中文配音'], ['publish', '发布', '核对素材并同步到桌宠']];
const genMoney = cents => '¥' + (cents / 100).toFixed(2);
// 向导的逐屏顺序：三种动画、四句配音各占一屏。
const GEN_FLOW = [['identity', ''], ['image', ''], ['actions', ''], ['voice', ''], ['publish', '']];
const genFlowIndex = () => Math.max(0, GEN_FLOW.findIndex(([step, state]) => step === gen.step && (!state || state === gen.action)));
function genFlowGate(step, state) {
  const { draft, project, character: id } = gen;
  const character = characters().find(item => item.id === id) || {};
  if (step === 'image' && !project.assets[draft.base]) return '请先选用一张基准图，再继续制作动画。';
  if (step === 'actions') {
    const todo = STATES.filter(([key]) => !(project.selected[key + ':video'] || character[key])).map(item => item[1]);
    if (todo.length) return '三段动画都要选用后才能继续，还差：' + todo.join('、') + '。';
  }
  if (step === 'publish') {
    const missing = STATES.filter(([key, label]) => !(project.selected[key + ':video'] || character[key])).map(item => item[1]);
    if (missing.length) return '还不能发布：缺少' + missing.join('、') + '动画，请点上一步补齐。';
  }
  return '';
}
function genScrollToFlow() { if (gen) window.scrollTo({ top: Math.max(0, $('space-flow').getBoundingClientRect().top + window.scrollY - 16), behavior: 'auto' }); }
function genWizardScroll() { window.scrollTo({ top: Math.max(0, $('gen-nav').getBoundingClientRect().top + window.scrollY - 16), behavior: reducedMotion ? 'auto' : 'smooth' }); }
function genWizardSync() {
  if (!gen || !gen.project) return;
  const index = genFlowIndex(), [step, state] = GEN_FLOW[index], last = index === GEN_FLOW.length - 1;
  const scene = (VOICE_SCENES.find(item => item[0] === state) || [])[1];
  const gate = genFlowGate(step, state);
  $('wiz-bar').hidden = false;
  $('gen-workspace').dataset.scene = gen.action;
  $('wiz-where').textContent = '第 ' + (GEN_STEPS.findIndex(item => item[0] === step) + 1) + ' / ' + GEN_STEPS.length + ' 步 · ' + GEN_STEPS.find(item => item[0] === step)[1] + (scene ? ' · ' + scene : '');
  $('wiz-gate').textContent = gate;
  $('wiz-prev').dataset.unavailable = String(index === 0);
  $('wiz-next').dataset.unavailable = String(Boolean(gate));
  $('wiz-next').textContent = last ? '检查并发布' : '下一步';
  for (const id of ['wiz-prev', 'wiz-next']) $(id).disabled = gen.busy || $(id).dataset.unavailable === 'true';
}
async function genWizardMove(delta) {
  if (!gen || gen.busy) return;
  const from = genFlowIndex();
  if (delta > 0 && from === GEN_FLOW.length - 1) {
    const gate = genFlowGate(...GEN_FLOW[from]);
    if (gate) { toast(gate, true); return; }
    await genRun(genPublishPreview);
    return;
  }
  if (delta > 0) { const gate = genFlowGate(...GEN_FLOW[from]); if (gate) { toast(gate, true); return; } }
  if (gen.dirty) { await genRun(genSave); if (!gen || gen.dirty) return; }
  const [step, state] = GEN_FLOW[Math.min(GEN_FLOW.length - 1, Math.max(0, from + delta))];
  genNavigate(step, state, true);
  genWizardScroll();
}
function genJump(step) {
  if (!gen || !gen.project) return;
  const target = GEN_FLOW.findIndex(item => item[0] === step), from = genFlowIndex();
  for (let i = from; i < target; i++) {
    const gate = genFlowGate(...GEN_FLOW[i]);
    if (gate) { toast(gate, true); return; }
  }
  genNavigate(step, GEN_FLOW[target][1], true);
  genWizardScroll();
}
const genClone = value => JSON.parse(JSON.stringify(value));
const genPath = (op, extra = '') => '/api/generation/' + op + '?character=' + encodeURIComponent(gen.character) + extra;

function resetGen() {
  clearTimeout(genPoll);
  if (gen) for (const value of gen.urls.values()) value.then(url => URL.revokeObjectURL(url)).catch(() => {});
  genBusy(false);
  $('gen-operation').hidden = true;
  gen = null;
  $('gen-dialog').close();
}

async function openGen(id) {
  if (gen && gen.dirty) {
    try { await genSave(); } catch (error) { toast(error.message, true); return; }
  }
  resetGen();
  genCharId = id;
  gen = { character: id, project: null, draft: null, service: null, dirty: false, busy: false, urls: new Map(), count: 1, instruction: '', retry: null, step: 'identity', action: 'sleeping', pending: new Map(), traceOpen: new Map(), pollError: '' };
  render();
  setTimeout(genScrollToFlow, 0);
  const session = gen;
  try {
    const [project, service] = await Promise.all([api(genPath('project')).then(response => response.json()), api('/api/generation/status').then(response => response.json())]);
    if (session !== gen) return;
    gen.project = project;
    gen.draft = genClone(project.draft);
    if (!gen.draft.name) gen.draft.name = (characters().find(character => character.id === id) || {}).name || '';
    gen.service = service;
    renderGenForm();
    genScrollToFlow();
    renderGenService();
    renderGenHistory();
    genSchedulePoll();
  } catch (error) {
    if (session !== gen) return;
    $('gen-workspace').replaceChildren(el('p', 'empty', error.message), genButton('重新读取', () => openGen(id)));
    toast(error.message, true);
  }
}

async function closeGen() {
  if (gen && gen.busy) return;
  if (gen && gen.dirty) {
    try { await genSave(); } catch (error) { toast(error.message, true); return; }
  }
  openCharId = genCharId;
  genCharId = '';
  resetGen();
  render();
}

function renderGen(character) {
  $('gen-title').textContent = (gen && gen.draft ? gen.draft.name || '未命名角色' : character.name || '新角色') + ' · 创作台';
  if (!gen || !gen.project) {
    $('gen-save-state').textContent = '正在读取';
    $('gen-workspace').replaceChildren(el('p', 'muted', '正在读取保存的草稿和任务…'));
    $('gen-service').replaceChildren();
    for (const id of ['gen-nav', 'gen-options', 'gen-activity', 'gen-history']) { $(id).replaceChildren(); delete $(id).dataset.state; }
    $('gen-toolbar').hidden = true;
    $('wiz-bar').hidden = true;
    $('gen-history-panel').hidden = true;
  }
}

function genButton(text, handler, primary = false) {
  const button = el('button', 'btn' + (primary ? ' btn-ink' : ''), text);
  button.type = 'button';
  button.addEventListener('click', () => genRun(() => handler(button), button));
  return button;
}

async function genRun(task, button) {
  if (!gen || gen.busy) return;
  const session = gen;
  session.busy = true;
  const label = button && button.textContent;
  if (button) { button.textContent = '处理中…'; button.setAttribute('aria-busy', 'true'); }
  $('gen-operation').hidden = false;
  $('gen-operation').textContent = label ? '正在处理：' + label + '…' : '正在上传或保存，请稍候…';
  genBusy(true);
  genSaveState();
  try { await task(); } catch (error) { toast(error.message, true); }
  finally {
    if (button) { button.textContent = label; button.removeAttribute('aria-busy'); }
    if (session === gen) { session.busy = false; genBusy(false); $('gen-operation').hidden = true; genSaveState(); }
  }
}

async function genJSON(operation, options, extra = '') {
  const session = gen;
  if (!session) throw new Error('请重新打开创作台。');
  const result = await (await api(genPath(operation, extra), options)).json();
  if (session !== gen) throw new Error('创作台已关闭，请重新打开。');
  if (operation === 'cancel') await genRefreshCredits();
  return result;
}

async function genRefreshCredits() {
  const session = gen;
  try {
    const service = await (await api('/api/generation/status')).json();
    if (session === gen) { gen.service = service; renderGenService(); }
  } catch (_) { if (session === gen) genSchedulePoll(); }
}

function genBusy(active) { document.querySelectorAll('#view-gen button, #view-gen input, #view-gen textarea, #view-gen select, #logout').forEach(control => { control.disabled = active || control.dataset.unavailable === 'true'; }); }
function genSaveState() { if (gen) $('gen-save-state').textContent = gen.busy ? '正在处理…' : gen.remoteChanged ? '草稿已在其他页面修改，请重新读取' : gen.dirty ? '有未保存的修改' : '草稿已保存'; }
function genChanged() { gen.dirty = true; gen.retry = null; renderGenStepChecks(); scheduleImagePromptPreview(); genSaveState(); $('gen-title').textContent = (gen.draft.name || '未命名角色') + ' · 创作台'; }

function renderGenStepChecks() {
  const { draft, project, character: id } = gen;
  const character = characters().find(item => item.id === id) || {};
  const last = project.published?.at(-1);
  const selected = project.selected;
  const all = predicate => STATES.every(([state]) => predicate(state));
  const complete = {
    identity: Boolean(draft.profile?.trim()),
    image: Boolean(project.assets[draft.base]),
    actions: all(state => selected[state + ':video'] || character[state]),
    voice: VOICE_SCENES.every(([state]) => selected[state + ':speech'] || soundOf(id, state)),
    publish: Boolean(last && character.name === draft.name && (last['welcome:speech'] || '') === (selected['welcome:speech'] || '') && all(state => ['video', 'speech'].every(kind => {
      const key = state + ':' + kind;
      return (last[key] || '') === (selected[key] || '');
    })))
  };
  for (const mark of $('gen-nav').querySelectorAll('.gen-step-check')) mark.hidden = !complete[mark.closest('button').dataset.step];
  genWizardSync();
}

function scheduleImagePromptPreview() {
  const session = gen;
  clearTimeout(session.promptTimer);
  const output = $('gen-prompt-preview');
  if (session.step !== 'image' || !output) return;
  const mode = $('gen-prompt-mode').value;
  const version = (session.promptVersion || 0) + 1;
  session.promptVersion = version;
  output.textContent = '正在整理提示词…';
  session.promptTimer = setTimeout(async () => {
    if (session !== gen) return;
    try {
      const prompts = await genJSON('prompt-preview', { method: 'POST', json: { draft: session.draft, instruction: session.instruction } });
      if (session.promptVersion === version) output.textContent = prompts[mode];
    } catch (error) {
      if (session === gen && session.promptVersion === version) output.textContent = '提示词预览失败：' + error.message;
    }
  }, 200);
}

function genField(label, value, change, options = {}) {
  const wrapper = el('label', 'gen-field');
  wrapper.append(el('span', '', label));
  const input = el(options.rows ? 'textarea' : 'input');
  if (options.rows) input.rows = options.rows;
  else input.type = options.type || 'text';
  input.value = value ?? '';
  if (options.maxLength) input.maxLength = options.maxLength;
  for (const key of ['min', 'max', 'step', 'placeholder']) if (options[key] !== undefined) input[key] = options[key];
  input.addEventListener('input', () => { change(input.type === 'number' ? Number(input.value) : input.value); genChanged(); });
  wrapper.append(input);
  return wrapper;
}

function genSelect(label, values, current, change) {
  const wrapper = el('label', 'gen-field');
  wrapper.append(el('span', '', label));
  const select = el('select');
  for (const [value, text] of values) {
    const option = el('option', '', text);
    option.value = value;
    option.selected = String(current) === String(value);
    select.append(option);
  }
  select.addEventListener('change', () => { change(select.value); genChanged(); });
  wrapper.append(select);
  return wrapper;
}

function genDetails(title, ...children) {
  const box = el('details', 'gen-advanced');
  box.append(el('summary', '', title), ...children);
  return box;
}

function genSection(number, title, description) {
  const section = el('section', 'gen-step');
  const head = el('div', 'gen-step-head');
  const heading = el('h4', '', title);
  heading.tabIndex = -1;
  head.append(el('span', 'gen-no', number), heading);
  section.append(head, el('p', 'muted', description));
  return section;
}

function genNavigate(step, state, focus = false) {
  if (!gen || !gen.project) return;
  if (gen.step !== step) $('gen-history-panel').open = false;
  if (step === 'voice' && gen.step !== 'voice' && !state) state = 'welcome';
  gen.step = step;
  $('gen-options').hidden = step === 'publish' || step === 'actions';
  const scenes = step === 'voice' ? VOICE_SCENES : STATES;
  if (scenes.some(item => item[0] === state)) gen.action = state;
  else if (!scenes.some(item => item[0] === gen.action)) gen.action = scenes[0][0];
  for (const panel of document.querySelectorAll('[data-gen-step]')) panel.hidden = panel.dataset.genStep !== step;
  for (const panel of document.querySelectorAll('[data-gen-action]')) panel.hidden = false;
  for (const button of $('gen-nav').querySelectorAll('button')) {
    if (button.dataset.step === step) button.setAttribute('aria-current', 'step');
    else button.removeAttribute('aria-current');
  }
  scheduleImagePromptPreview();
  if (focus) document.querySelector('[data-gen-step="' + step + '"] h4')?.focus();
  renderGenHistory();
}

function renderGenService() {
  if (!gen || !gen.service) return;
  const service = gen.service;
  const panel = el('p', 'fine', '平台生成服务暂不可用，请稍后重试。可以继续编辑并保存草稿。');
  $('gen-service').replaceChildren(...(service.workerOnline ? [] : [panel]));
  $('gen-budget-info').textContent = '剩余 ' + service.credits + ' 积分 · 1 积分 = ¥0.10 · 生成前确认扣分';
}

async function genSave() {
  const session = gen;
  if (!session || !session.project) throw new Error('草稿尚未读取完成。');
  const saved = await genJSON('project', { method: 'PUT', json: { rev: session.project.rev, draft: session.draft } });
  session.project = saved;
  session.dirty = false;
  session.remoteChanged = false;
  genSaveState();
}

function genDialog(...content) {
  $('gen-dialog-body').replaceChildren(...content);
  if (!$('gen-dialog').open) $('gen-dialog').showModal();
}

async function genPrepare(request) {
  const session = gen;
  const key = genJobKey({ request });
  const seenJobs = gen.project.jobs.map(job => job.id);
  gen.pending.set(key, { phase: 'estimating', seenJobs });
  renderGenProgress();
  const input = Object.assign({ state: '', target: '', source: '', instruction: gen.instruction, count: gen.count }, request);
  let quote;
  try {
    await genSave();
    quote = await genJSON('estimate', { method: 'POST', json: input });
  } catch (error) {
    if (session === gen) { gen.pending.set(key, { phase: 'estimating', error: error.message, seenJobs }); renderGenProgress(); }
    throw error;
  }
  gen.pending.delete(key);
  renderGenProgress();
  const body = el('div', 'gen-confirm');
  gen.service.credits = quote.credits;
  renderGenService();
  const enough = quote.credits >= quote.creditCost;
  body.append(el('h3', '', '确认生成 · ' + genTaskName(input)), el('p', '', input.count + ' 个候选 · 消耗 ' + quote.creditCost + ' 积分'), el('p', '', '当前 ' + quote.credits + ' 积分' + (enough ? ' · 完成提交后剩余 ' + (quote.credits - quote.creditCost) + ' 积分' : ' · 积分不足，请先充值或减少候选数量')), el('p', 'fine', '1 积分 = ¥0.10，每个候选单独计分。提交时扣分；尚未开始调用的任务取消后退还。已调用模型的失败或取消不自动退款；继续查询和重新导出不扣分。'));
  if (!enough) body.append(genButton('去充值', () => {
    $('gen-dialog').close();
    openTopup();
    $('topup').scrollIntoView({ behavior: reducedMotion ? 'auto' : 'smooth', block: 'center' });
  }));
  if (['clone', 'previews'].includes(input.kind)) body.append(el('p', 'fine', '含桌宠上线、空闲中、忙碌中、需要确认各一句试听。每句合成占 1 积分，已计入上方合计。'));
  if (['image', 'prepare'].includes(input.kind)) body.append(el('p', 'fine', quote.imageModel + ' · 供应商预计合计 ' + genMoney(quote.estimateCents)));
  if (input.kind === 'rewrite' && input.target === 'prompt') {
    const intent = session.project.draft.actions[input.state].description.trim();
    body.append(el('b', '', '本次动作描述'), el('p', 'gen-dossier', intent || '未填写，将根据角色和当前状态设计动作。'));
  }
  if (quote.imagePrompt) body.append(el('b', '', '本次发给绘图模型的完整提示词'), el('p', 'gen-dossier', quote.imagePrompt));
  if (input.kind === 'prepare') body.append(el('p', 'fine', '基于用户原图整理；不会替换原图。生成完成后请检查角色，再选为基准图。'));
  if (!gen.service.workerOnline) body.append(el('p', 'muted', '平台生成服务暂不可用，请稍后重试。'));
  const payload = Object.assign({}, input, { quote: quote.quote, idempotency: crypto.randomUUID().replaceAll('-', '') });
  if (gen.retry && gen.retry.quote === quote.quote) payload.idempotency = gen.retry.idempotency;
  const errorText = el('p', 'gen-error');
  errorText.setAttribute('role', 'alert');
  const submit = genButton('确认并提交', async () => {
    errorText.textContent = '';
    gen.retry = payload;
    gen.pending.set(key, { phase: 'submitting', seenJobs });
    renderGenProgress();
    try {
      gen.project = await genJSON('submit', { method: 'POST', json: payload });
      gen.pending.delete(key);
    } catch (error) {
      if (session === gen) {
        gen.pending.set(key, { phase: 'submitting', error: error.message, seenJobs, previewSource: request.kind === 'previews' ? request.source : '' });
        errorText.textContent = '提交失败：' + error.message + '。请先刷新本步骤的候选状态再决定是否重试。';
      }
      throw error;
    } finally {
      if (session === gen) renderGenProgress();
    }
    gen.retry = null;
    await genRefreshCredits();
    $('gen-dialog').close();
    renderGenHistory();
    toast('任务已提交。完成后可在候选中比较和选择。');
  }, true);
  submit.dataset.unavailable = String(!enough || !gen.service.workerOnline);
  submit.disabled = submit.dataset.unavailable === 'true';
  body.append(submit, errorText);
  genDialog(body);
}

async function genEditRegion(source) {
  const image = new Image();
  image.src = await genAssetURL(source);
  await image.decode();
  const canvas = el('canvas', 'gen-region-canvas');
  const scale = Math.min(1, 1024 / Math.max(image.naturalWidth, image.naturalHeight));
  canvas.width = Math.max(1, Math.round(image.naturalWidth * scale));
  canvas.height = Math.max(1, Math.round(image.naturalHeight * scale));
  canvas.setAttribute('aria-label', '拖动框选基准图中要修改的位置');
  const ctx = canvas.getContext('2d');
  let region, start, pointer, instruction = '';
  const status = el('p', 'fine');
  status.setAttribute('aria-live', 'polite');
  const draw = () => {
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    if (region) {
      const x = region.left * canvas.width / 10000, y = region.top * canvas.height / 10000;
      const w = (region.right - region.left) * canvas.width / 10000, h = (region.bottom - region.top) * canvas.height / 10000;
      ctx.fillStyle = 'rgba(0,0,0,.52)';
      ctx.beginPath(); ctx.rect(0, 0, canvas.width, canvas.height); ctx.rect(x, y, w, h); ctx.fill('evenodd');
      ctx.strokeStyle = '#fff'; ctx.lineWidth = 2; ctx.strokeRect(x, y, w, h);
    }
  };
  const point = event => {
    const box = canvas.getBoundingClientRect();
    const unit = ratio => Math.round(10000 * Math.min(1, Math.max(0, ratio)));
    return [unit((event.clientX - box.left) / box.width), unit((event.clientY - box.top) / box.height)];
  };
  const update = event => {
    if (pointer !== event.pointerId) return;
    const [x, y] = point(event);
    region = x === start[0] || y === start[1] ? null : { left: Math.min(start[0], x), right: Math.max(start[0], x), top: Math.min(start[1], y), bottom: Math.max(start[1], y) };
    draw();
  };
  canvas.onpointerdown = event => {
    if (pointer != null || event.button !== 0) return;
    pointer = event.pointerId; start = point(event); canvas.setPointerCapture(pointer); update(event);
  };
  canvas.onpointermove = update;
  canvas.onpointerup = event => {
    if (pointer !== event.pointerId) return;
    update(event); pointer = null;
    status.textContent = region ? '已选好位置。重新拖动可以换区。' : '请拖动框选一块区域。';
  };
  canvas.onpointercancel = () => { pointer = null; region = null; status.textContent = ''; draw(); };
  draw();
  const editor = el('div', 'gen-editor');
  editor.append(el('h3', '', '局部修改基准图'), el('p', 'fine', '拖动框住要重画的部分，四周留一点余量。生成后可以预览，再决定是否选用。'), canvas, status,
    genField('希望怎么改？', '', value => { instruction = value; }, { rows: 2, maxLength: 2000, placeholder: '例如，把围巾改成酒红色，保留原来的针织纹理' }),
    genButton('查看修图报价', async () => {
      if (!region || !instruction.trim()) { status.textContent = '请先框选位置并填写修改要求。'; return; }
      if (gen.draft.base !== source) throw new Error('基准图已更新，请重新框选。');
      await genPrepare({ kind: 'image', target: 'base', source, region, instruction: instruction.trim(), count: 1 });
    }, true));
  genDialog(editor);
}

async function genEditFrame(target, id) {
  if (!id) throw new Error('请先上传或生成一张图片。');
  const image = new Image();
  image.src = await genAssetURL(id);
  await image.decode();
  const canvas = el('canvas', 'gen-canvas');
  canvas.width = 768;
  canvas.height = 768;
  const context = canvas.getContext('2d');
  const values = { scale: 1, horizontal: 0, vertical: 0 };
  const draw = () => {
    context.fillStyle = gen.draft.background === 'green' ? '#00ff00' : '#0000ff';
    context.fillRect(0, 0, 768, 768);
    const ratio = Math.min(768 / image.width, 768 / image.height) * values.scale;
    const width = image.width * ratio;
    const height = image.height * ratio;
    context.drawImage(image, (768 - width) / 2 + values.horizontal, (768 - height) / 2 + values.vertical, width, height);
  };
  const editor = el('div', 'gen-editor');
  editor.append(el('h3', '', '编辑 ' + target), el('p', 'fine', '缩放和移动可调整裁切。原图背景仍会保留；复杂背景请通过 AI 编辑提示词处理。'), canvas);
  for (const [name, label, min, max, step] of [['scale', '缩放', 0.2, 3, 0.05], ['horizontal', '水平位置', -500, 500, 5], ['vertical', '垂直位置', -500, 500, 5]]) {
    const field = el('label', 'gen-field', label);
    const range = el('input');
    Object.assign(range, { type: 'range', min, max, step, value: values[name] });
    range.addEventListener('input', () => { values[name] = Number(range.value); draw(); });
    field.append(range);
    editor.append(field);
  }
  editor.append(genButton('保存为新帧图', async () => {
    const blob = await new Promise(resolve => canvas.toBlob(resolve, 'image/png'));
    if (!blob) throw new Error('画布导出失败');
    genSetFrame(target, await genUpload(new File([blob], 'edited-frame.png', { type: 'image/png' })));
    $('gen-dialog').close();
  }, true));
  draw();
  genDialog(editor);
}

function genPublishContent() {
  const content = el('div', 'gen-publish-grid');
  const missing = [];
  const character = characters().find(item => item.id === gen.character) || {};
  for (const [state, label] of VOICE_SCENES) {
    const section = el('section', 'gen-publish-state');
    section.append(el('b', '', label));
    for (const kind of (state === 'welcome' ? ['speech'] : ['video', 'speech'])) {
      const job = gen.project.jobs.find(item => item.id === gen.project.selected[state + ':' + kind] && item.status === 'succeeded' && !item.cancel && item.output);
      section.append(el('p', 'fine', kind === 'video' ? '动画' : '配音'));
      if (job) {
        section.append(genPreview(job.output), el('p', 'fine', '已选用新版本'));
        if (JSON.stringify(genParameters(gen.draft, job.request)) !== JSON.stringify(genParameters(job.snapshot, job.request))) section.append(el('p', 'fine', '基于旧参数生成，请检查是否仍然适用。'));
      } else {
        const existing = kind === 'video' ? character[state] : soundOf(gen.character, state);
        if (existing) section.append(el('p', 'fine', '沿用桌宠现有' + (kind === 'video' ? '动画' : '声音')));
        else {
          section.append(el('p', kind === 'video' ? 'gen-error' : 'fine', kind === 'video' ? '缺少动画，请先生成并选用' : '未设置配音（可选）'));
          if (kind === 'video') missing.push(label);
        }
      }
    }
    const link = el('button', 'btn', state === 'welcome' ? '去制作上线配音' : '去制作' + label + '动画');
    link.type = 'button';
    link.addEventListener('click', () => { $('gen-dialog').close(); genNavigate(state === 'welcome' ? 'voice' : 'actions', state, true); });
    section.append(link);
    content.append(section);
  }
  return { content, missing };
}

function renderGenPublishReview() {
  const root = $('gen-publish-review');
  if (!root) return;
  const signature = JSON.stringify([gen.project.selected, gen.draft, characters().find(item => item.id === gen.character), config.stateAudio]);
  if (root.dataset.state === signature) return;
  root.dataset.state = signature;
  const { content, missing } = genPublishContent();
  root.replaceChildren(el('p', missing.length ? 'gen-error' : 'fine', missing.length ? '待补齐：' + missing.join('、') + '动画。点击对应状态下的按钮继续制作。' : '三种状态的动画已就绪，可以预览并发布。'), content);
}

async function genPublishPreview() {
  await genSave();
  const { content: states, missing } = genPublishContent();
  const content = el('div', 'gen-publish-preview');
  content.append(el('h3', '', '发布 ' + (gen.draft.name || '未命名角色') + ' 到 DutyOn'), el('p', 'fine', '只有选中的 GIF 和配音进入同步目录。未重新选用的状态沿用现有素材；在线设备按现有同步周期更新。'), states);
  if (missing.length) content.append(el('p', 'gen-error', '还不能发布：请先为' + missing.join('、') + '生成并选用动画。'));
  else content.append(genButton('确认发布选中版本', async () => {
    const result = await genJSON('publish', { method: 'POST', json: { rev: configRev } });
    configRev = result.rev;
    $('gen-dialog').close();
    await refresh();
    await genPollProject(true);
    toast('已发布。桌宠和设备联网且同步正常时会获取新素材。');
  }, true));
  genDialog(content);
}

function genSchedulePoll() { clearTimeout(genPoll); genPoll = setTimeout(genPollProject, 5000); }
async function genPollProject(force = false) {
  const session = gen;
  if (!session || !session.project || !token) return;
  try {
    if ((!session.busy || force) && !document.hidden) {
      const [project, service] = await Promise.all([api(genPath('project')).then(response => response.json()), api('/api/generation/status').then(response => response.json())]);
      if (session !== gen) return;
      const changed = JSON.stringify(project.jobs) !== JSON.stringify(session.project.jobs) || JSON.stringify(project.selected) !== JSON.stringify(session.project.selected);
      session.pollError = '';
      if (project.rev !== session.project.rev) {
        session.remoteChanged = true;
        session.project.jobs = project.jobs;
        session.project.assets = project.assets;
        session.project.selected = project.selected;
        session.project.published = project.published;
        session.project.archivedCostCents = project.archivedCostCents;
        genSaveState();
      } else session.project = project;
      for (const [key, pending] of session.pending) {
        if (pending.error && project.jobs.some(job => (genJobKey(job) === key || (pending.previewSource && job.previewOf === pending.previewSource)) && !pending.seenJobs.includes(job.id))) session.pending.delete(key);
      }
      if (changed) renderGenHistory();
      if (JSON.stringify(service) !== JSON.stringify(session.service)) { session.service = service; renderGenService(); }
      renderGenProgress();
    }
  } catch (error) { if (session === gen) { session.pollError = error.message; renderGenActivity(); } }
  finally { if (session === gen) genSchedulePoll(); }
}

$('gen-back').addEventListener('click', closeGen);
$('wiz-prev').addEventListener('click', () => genWizardMove(-1));
$('wiz-next').addEventListener('click', () => genWizardMove(1));
$('gen-dialog-close').addEventListener('click', () => $('gen-dialog').close());
$('gen-save').addEventListener('click', () => genRun(async () => { await genSave(); renderGenHistory(); toast('草稿已保存。'); }));
$('gen-reload').addEventListener('click', () => {
  if (!gen || gen.busy) return;
  if (gen.dirty) genDialog(el('p', '', '重新读取会丢弃当前未保存文字。可先复制文字备份。'), genButton('丢弃本页修改并读取', () => { gen.dirty = false; return openGen(gen.character); }));
  else openGen(gen.character);
});

$('char-regen').addEventListener('click', () => { if (openCharId) openGen(openCharId); });
window.addEventListener('beforeunload', event => { if (gen && gen.dirty) { event.preventDefault(); event.returnValue = ''; } });
