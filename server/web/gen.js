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
  for (const button of document.querySelectorAll('[data-gen-action-button]')) button.setAttribute('aria-pressed', String(button.dataset.genActionButton === gen.action));
  for (const button of $('gen-nav').querySelectorAll('button')) {
    if (button.dataset.step === step) button.setAttribute('aria-current', 'step');
    else button.removeAttribute('aria-current');
  }
  scheduleImagePromptPreview();
  if (focus) document.querySelector('[data-gen-step="' + step + '"] h4')?.focus();
  renderGenHistory();
}

function genActionTabs(kind) {
  const tabs = el('div', 'gen-action-tabs');
  tabs.setAttribute('aria-label', '选择动作状态');
  for (const [state, label, , description] of (kind === 'speech' ? VOICE_SCENES : STATES)) {
    const button = el('button', 'gen-action-tab');
    button.type = 'button';
    button.dataset.genActionButton = state;
    const picked = kind && gen.project.selected[state + ':' + kind];
    button.append(el('b', '', label + (picked ? ' ✓' : '')), el('span', '', picked ? '已选用' : description));
    button.addEventListener('click', () => { gen.action = state; genNavigate(gen.step, state); const target = document.querySelector('[data-gen-step="' + gen.step + '"] [data-gen-action="' + state + '"]'); if (target && target.tagName === 'DETAILS') target.open = true; if (target) window.scrollTo({ top: Math.max(0, target.getBoundingClientRect().top + window.scrollY - 70), behavior: 'auto' }); });
    tabs.append(button);
  }
  return tabs;
}

function renderGenService() {
  if (!gen || !gen.service) return;
  const service = gen.service;
  const panel = el('p', 'fine', '平台生成服务暂不可用，请稍后重试。可以继续编辑并保存草稿。');
  $('gen-service').replaceChildren(...(service.workerOnline ? [] : [panel]));
  $('gen-budget-info').textContent = '剩余 ' + service.credits + ' 积分 · 1 积分 = ¥0.10 · 生成前确认扣分';
}

function renderGenForm() {
  if (!gen || !gen.draft) return;
  const draft = gen.draft;
  const profile = genSection('1', '联网查询角色资料', '填写角色名和所属作品，点击「联网查询角色资料」。打开查询结果，确认是你要的版本后点「采纳」，再进入角色形象。');
  const identity = el('div', 'gen-two');
  identity.append(genField('角色名称', draft.name, value => { draft.name = value; }, { maxLength: 80, placeholder: '填写角色的名字' }), genField('所属作品 / 版本', draft.work, value => { draft.work = value; }, { maxLength: 200, placeholder: '原创角色也可以写“原创”' }));
  profile.append(identity, genField('角色描述（用户提供）', draft.characterBrief, value => { draft.characterBrief = value; }, { rows: 4, maxLength: 6000, placeholder: '描述外观、身份、物种、性格、典型习惯和说话方式；不知道的部分可留空。' }), genDetails('补充动作与外观限制（可选）', genField('动作与外观限制', draft.constraints, value => { draft.constraints = value; }, { rows: 2, maxLength: 2000, placeholder: '例如：保持站姿，不使用桌椅；没有猫耳，不添加尾巴。' })));
  const profileFields = el('details', 'gen-advanced');
  profileFields.append(el('summary', '', '当前草稿 · 已采纳的资料与来源'), genField('角色背景、性格与口吻', draft.profile, value => { draft.profile = value; }, { rows: 4, maxLength: 6000 }), genField('资料来源 / 配音版本', draft.sources, value => { draft.sources = value; }, { rows: 2, maxLength: 4000 }));
  const hasResearch = gen.project.jobs.some(job => job.request.kind === 'research');
  profile.append(genButton(hasResearch || draft.profile ? '重新联网查询角色资料' : '联网查询角色资料', () => genPrepare({ kind: 'research' }), true), genTaskView({ kind: 'research' }), profileFields);

  const image = genSection('2', '选一张图作为角色形象', '有原图时，上传图片并选择基准图风格。也可以按角色资料设计。选用满意的基准图后，再去制作动画。');
  const mode = el('select');
  mode.id = 'gen-prompt-mode';
  for (const [value, label] of [['image', '按角色资料设计'], ['prepare', '从原图提取']]) {
    const option = el('option', '', label);
    option.value = value;
    mode.append(option);
  }
  mode.value = gen.imageMode || (draft.reference ? 'prepare' : 'image');
  const modeLabel = el('label', 'gen-field');
  modeLabel.append(el('span', '', '形象制作方式'), mode);
  const source = el('div', 'gen-frame');
  source.append(genUploadButton(draft.reference ? '更换角色原图' : '上传角色原图', '.png,.jpg,.jpeg,.gif', async file => genSetFrame('reference', await genUpload(file))));
  if (draft.reference) source.append(genPreview(draft.reference));
  source.append(genField('要提取哪个角色？（多人图请填写）', draft.subject, value => { draft.subject = value; }, { maxLength: 400, placeholder: '例如：右侧穿红色外套的人物' }));
  source.append(genSelect('基准图风格', PREPARE_STYLES, draft.prepareStyle || '', value => { draft.prepareStyle = value; }));
  const preview = el('p', 'gen-dossier gen-live-prompt');
  preview.id = 'gen-prompt-preview';
  const submit = genButton('', () => genPrepare({ kind: mode.value, target: 'base' }), true);
  const syncMode = () => {
    source.hidden = mode.value !== 'prepare';
    submit.textContent = source.hidden ? '根据资料生成形象' : '按所选风格生成基准图';
  };
  mode.addEventListener('change', () => { gen.imageMode = mode.value; syncMode(); scheduleImagePromptPreview(); });
  syncMode();
  image.append(modeLabel, source);
  if (!draft.profile) image.append(genButton('去第 1 步查询角色资料', () => genNavigate('identity', '', true)));
  image.append(genField('图片生成 / 编辑提示词', draft.imagePrompt, value => { draft.imagePrompt = value; }, { rows: 2, maxLength: 6000, placeholder: '可补充外貌、服饰等要求。已采纳的角色资料会自动加入完整提示词。' }), el('b', '', '本次完整绘图提示词'), preview, submit, genTaskView({ kind: 'image', target: 'base' }, draft.base));
  if (draft.base) image.append(genButton('局部修改基准图', () => genEditRegion(draft.base)));
  image.append(genDetails('直接上传基准图、编辑画布或更换背景', genUploadButton('上传基准图', '.png,.jpg,.jpeg,.gif', async file => genSetFrame('base', await genUpload(file))), genButton('编辑基准图画布', () => genEditFrame('base', draft.base)), genSelect('纯色背景', [['green', '绿幕'], ['blue', '蓝幕（角色含绿色时）']], draft.background, value => { draft.background = value; })));
  const actions = genSection('3', '制作三种动画', '三种状态各做一段动画，三段都选用后才能进入下一步。点标题可展开或收起，每段依次确定提示词、首尾帧和最终 GIF。');
  for (const [state] of STATES) actions.append(genAnimationEditor(state));
  const videoSizes = gen.service.models.video === 'MiniMax-H3' ? [['768P', '768P'], ['2K', '2K']] : [['480P', '480P'], ['768P', '768P']];
  actions.append(genDetails('动画规格 · 5 秒循环', genSelect('分辨率', videoSizes, draft.resolution, value => { draft.resolution = value; })));
  const voice = genSection('4', '制作音色与中文配音', '先创建音色，再为四个场景各做一句配音，配音可以留空。点标题可展开或收起，每句都可以试听、选用或重新生成。');
  const sample = el('div', 'gen-voice-ref');
  sample.append(genUploadButton('上传录音', '.wav,.mp3,.m4a,.ogg,.flac', async file => { draft.voiceSample = await genUpload(file); genChanged(); renderGenForm(); }));
  if (draft.voiceSample) sample.append(genPreview(draft.voiceSample));
  const consent = el('label', 'gen-consent');
  const consentInput = el('input');
  consentInput.type = 'checkbox';
  consentInput.checked = draft.consent;
  consentInput.addEventListener('change', () => { draft.consent = consentInput.checked; genChanged(); });
  consent.append(consentInput, document.createTextNode('我拥有或已取得该声音素材的使用授权'));
  const enrollment = el('details', 'gen-line gen-enroll');
  enrollment.append(el('summary', 'gen-scene-title', '音色 · ' + (draft.voiceId ? '✓ 已选用，可更换录音或音色' : '先创建并选用音色')));
  gen.openScenes ||= new Map();
  enrollment.open = gen.openScenes.has('enroll') ? gen.openScenes.get('enroll') : !draft.voiceId;
  enrollment.addEventListener('toggle', () => { if (gen) gen.openScenes.set('enroll', enrollment.open); });
  enrollment.append(el('p', 'fine', '请上传 30–60 秒清晰的单人中文录音，避开配乐和其他人声。'), sample, consent, el('p', 'fine', draft.voiceId ? '这个音色可用于下面四个场景。' : '尚未选用音色。克隆完成后，请点击“选用这个音色”。'), genButton('创建音色并生成四句试听', () => genPrepare({ kind: 'clone', count: 1 })), genTaskView({ kind: 'clone' }));
  voice.append(enrollment);
  gen.openScenes ||= new Map();
  const speechDone = key => Boolean(gen.project.selected[key + ':speech'] || soundOf(gen.character, key));
  const firstSpeechTodo = draft.voiceId ? VOICE_SCENES.find(([key]) => !speechDone(key)) : null;
  for (const [state, label] of VOICE_SCENES) {
    const action = draft.actions[state] ||= { text: '', spokenText: '', speed: 1 };
    const line = el('details', 'gen-line');
    line.dataset.genAction = state;
    line.append(el('summary', 'gen-scene-title', '配音 ' + (VOICE_SCENES.findIndex(item => item[0] === state) + 1) + ' / ' + VOICE_SCENES.length + ' · ' + label + (speechDone(state) ? ' ✓ 已就绪' : ' · 待制作')));
    const openKey = 'speech:' + state;
    line.open = gen.openScenes.has(openKey) ? gen.openScenes.get(openKey) : Boolean(firstSpeechTodo && firstSpeechTodo[0] === state);
    line.addEventListener('toggle', () => { if (gen) gen.openScenes.set(openKey, line.open); });
    const editor = el('div');
    editor.append(genField('展示台词', action.text, value => { action.text = value; }, { rows: 2, maxLength: 400, placeholder: gen.service.sampleLines?.[state] || '留空时使用该场景的示例台词' }), genDetails('调整读音和语速（可选）', genField('实际朗读文本（可选，用于多音字 / 专名）', action.spokenText, value => { action.spokenText = value; }, { maxLength: 400 }), genField('语速', action.speed, value => { action.speed = value; }, { type: 'number', min: 0.5, max: 2, step: 0.1 })), genButton('生成这句配音', () => genPrepare({ kind: 'speech', state }), true));
    line.append(editor, genTaskView({ kind: 'speech', state }));
    voice.append(line);
  }
  const settings = el('details', 'gen-advanced');
  settings.append(el('summary', '', 'GIF 导出参数'));
  const settingsGrid = el('div', 'gen-two');
  settingsGrid.append(genField('GIF 尺寸（像素）', draft.size, value => { draft.size = value; }, { type: 'number', min: 240, max: 640, step: 16 }), genField('GIF 帧率', draft.fps, value => { draft.fps = value; }, { type: 'number', min: 10, max: 24, step: 1 }), genField('抠色阈值（0.01–0.50）', draft.similarity, value => { draft.similarity = value; }, { type: 'number', min: 0.01, max: 0.5, step: 0.01 }));
  settings.append(settingsGrid, el('p', 'fine', '修改参数后，在已有动画候选上点“仅重新导出”，复用原视频，不再次调用视频模型。'));
  const publish = genSection('5', '检查选定版本，再发布到桌宠', '对照下面的清单核对三段动画。配音可以留空。材料齐全后点「检查并发布」，在预览窗口确认后才会同步到桌宠。');
  const review = el('div', 'gen-publish-review');
  review.id = 'gen-publish-review';
  actions.append(settings);
  publish.append(review, genButton('检查并发布', genPublishPreview, true));
  for (const [panel, step] of [[profile, 'identity'], [image, 'image'], [actions, 'actions'], [voice, 'voice'], [publish, 'publish']]) {
    panel.dataset.genStep = step;
    panel.setAttribute('aria-label', GEN_STEPS.find(item => item[0] === step)[1]);
  }
  const nav = GEN_STEPS.map(([step, title, description], index) => {
    const button = el('button', 'gen-nav-item');
    button.type = 'button';
    button.dataset.step = step;
    const text = el('span');
    const heading = el('b', '', title);
    const mark = el('span', 'gen-step-check', '✓');
    mark.setAttribute('role', 'img');
    mark.setAttribute('aria-label', '已完成');
    mark.title = '已完成';
    heading.append(mark);
    text.append(heading, el('small', '', description));
    button.append(el('span', 'gen-nav-number', index + 1), text);
    button.addEventListener('click', () => genJump(step));
    return button;
  });
  $('gen-nav').replaceChildren(...nav);
  const options = el('details', 'gen-options');
  options.append(el('summary', '', '本次生成选项 · ' + gen.count + ' 个候选'), genSelect('本次候选数量', [['1', '1 个（默认）'], ['2', '2 个'], ['3', '3 个']], gen.count, value => { gen.count = Number(value); options.querySelector('summary').textContent = '本次生成选项 · ' + gen.count + ' 个候选'; }), genField('本次 AI 修改要求（可选）', gen.instruction, value => { gen.instruction = value; }, { rows: 2, maxLength: 2000, placeholder: '例如：动作幅度小一点，保留角色惯用口吻' }), el('p', 'fine', '适用于下一次生成或改写。每次提交前会再次确认费用。'));
  $('gen-options').replaceChildren(options);
  $('gen-workspace').replaceChildren(profile, image, actions, voice, publish);
  $('gen-toolbar').hidden = false;
  genNavigate(gen.step);
  renderGenProgress();
  genSaveState();
  $('gen-title').textContent = (draft.name || '未命名角色') + ' · 创作台';
}

function genSetFrame(target, id) {
  if (target === 'base' || target === 'reference') gen.draft[target] = id;
  else {
    const [state, side, index] = target.split(':');
    if (side === 'reference') gen.draft.actions[state].references[Number(index)].asset = id;
    else gen.draft.actions[state][side === 'first' ? 'first' : 'last'] = id;
  }
  genChanged();
  renderGenForm();
}

function genDrawControls(label, request, prepare) {
  const row = el('div', 'gen-draw-controls');
  const key = genJobKey({ request });
  gen.drawCounts ||= {};
  const select = el('select');
  select.setAttribute('aria-label', label + '的候选数量');
  for (const n of [1, 2, 3]) select.append(new Option(n + ' 个候选', String(n)));
  select.value = String(gen.drawCounts[key] || 1);
  select.addEventListener('change', () => { gen.drawCounts[key] = Number(select.value); });
  const button = genButton(label, () => {
    if (prepare) prepare();
    return genPrepare({ ...request, count: Number(select.value), instruction: '' });
  }, true);
  row.append(select, button);
  return { row, button };
}

function genFrameCard(state, side, title) {
  const draft = gen.draft, action = draft.actions[state];
  const target = state + ':' + side, field = side + 'Prompt';
  const frame = el('section', 'gen-frame');
  const suggestion = side === 'first' ? '画出动作开始前的准备姿势，全身居中，目光和朝向清晰。' : '画出动作结束时的收势，与首帧保持相同景别、朝向和角色比例，便于循环。';
  let prompt = action[field] ?? suggestion;
  const request = { kind: 'image', target };
  const draw = genDrawControls('抽' + title + '候选', request, () => {
    if (!prompt.trim()) throw new Error('请填写' + title + '提示词');
    action[field] = prompt;
  });
  draw.button.dataset.unavailable = String(!draft.base);
  draw.button.disabled = gen.busy || !draft.base;
  frame.append(el('h5', '', title + (action[side] ? ' · 已选用' : ' · 待选择')), genField(title + '提示词', prompt, value => { action[field] = prompt = value; }, { rows: 2, maxLength: 2000 }), draw.row);
  const other = [genUploadButton('上传并选用', '.png,.jpg,.jpeg,.gif', async file => genSetFrame(target, await genUpload(file)))];
  if (draft.base) other.push(genButton('用基准图作' + title, () => genSetFrame(target, draft.base)));
  for (const [i, ref] of (action.references || []).entries()) other.push(genButton('用参考图 ' + (i+1), () => genSetFrame(target, ref.asset)));
  if (action[side]) other.push(genButton('编辑已选帧', () => genEditFrame(target, action[side])));
  frame.append(genDetails('使用已有图片', ...other), genTaskView(request, action[side]));
  return frame;
}

function genAnimationEditor(state) {
  const action = gen.draft.actions[state];
  const card = el('details', 'gen-action gen-animation-editor');
  card.dataset.genAction = state;
  const sceneInfo = STATES.find(item => item[0] === state);
  const sceneDone = gen.project.selected[state + ':video'] || (characters().find(item => item.id === gen.character) || {})[state];
  card.append(el('summary', 'gen-scene-title', '动画 ' + (STATES.findIndex(item => item[0] === state) + 1) + ' / 3 · ' + sceneInfo[1] + (sceneDone ? ' ✓ 已就绪' : ' · 待制作')));
  gen.openScenes ||= new Map();
  const firstTodo = STATES.find(([key]) => !(gen.project.selected[key + ':video'] || (characters().find(item => item.id === gen.character) || {})[key]));
  card.open = gen.openScenes.has(state) ? gen.openScenes.get(state) : Boolean(firstTodo && firstTodo[0] === state);
  card.addEventListener('toggle', () => { if (gen) gen.openScenes.set(state, card.open); });
  const editor = el('section', 'gen-animation-stage');
  const frames = el('section', 'gen-animation-stage');
  const output = el('section', 'gen-animation-stage');
  const request = { kind: 'video', state };
  const draw = genDrawControls('抽动画候选', request);
  const hint = el('p', 'fine');
  const updateGate = () => {
    const missing = [];
    if (!action.prompt?.trim()) missing.push('填写动画提示词');
    if (!action.first) missing.push('选用首帧');
    if (!action.linked && !action.last) missing.push('选用尾帧');
    draw.button.dataset.unavailable = String(Boolean(missing.length));
    draw.button.disabled = gen.busy || Boolean(missing.length);
    hint.textContent = missing.length ? '还需' + missing.join('、') + '。' : '预览 GIF 后点「选用这段动画」。再抽一批会保留当前选择。';
  };
  const rewrite = { kind: 'rewrite', state, target: 'prompt', count: 1, instruction: '' };
  editor.append(el('h4', '', '写动画提示词'), genField('希望角色做什么？', action.description, value => { action.description = value; }, { rows: 2, maxLength: 2000 }), genField('动画提示词', action.prompt, value => { action.prompt = value; updateGate(); }, { rows: 3, maxLength: 6000 }), genButton('生成首帧和动画提示词', () => genPrepare(rewrite)), genTaskView(rewrite));
  const linked = el('label', 'gen-consent');
  const checkbox = el('input');
  checkbox.type = 'checkbox'; checkbox.checked = action.linked;
  checkbox.addEventListener('change', () => { action.linked = checkbox.checked; genChanged(); renderGenForm(); });
  linked.append(checkbox, document.createTextNode('尾帧使用已选首帧，首尾同姿势循环'));
  const pair = el('div', action.linked ? 'gen-linked-frame' : 'gen-two');
  pair.append(genFrameCard(state, 'first', '首帧'));
  if (!action.linked) pair.append(genFrameCard(state, 'last', '尾帧'));
  frames.append(el('h4', '', '选定首尾帧'));
  if (gen.draft.base) {
    const reference = el('figure', 'gen-frame-base');
    const caption = el('figcaption');
    caption.append(el('strong', '', '角色基准图'), el('p', 'fine', '每次抽帧都以这张图为参考。下方提示词描述这一帧的姿势、视线和表情。'));
    reference.append(genPreview(gen.draft.base), caption);
    frames.append(reference);
  } else {
    frames.append(genButton('前往第二步选用基准图', () => genNavigate('image', '', true)));
  }
  frames.append(linked, pair);
  output.append(el('h4', '', '抽选最终动画'), hint, draw.row, genTaskView(request));
  updateGate();
  card.append(editor, frames, output);
  return card;
}

// Show the latest draw together, with the current pick pinned even after another draw.
function renderGenDraw(view, jobs, pending, selected) {
  const request = view.genRequest;
  const video = request.kind === 'video';
  const pick = video ? selected?.output : view.genAsset;
  const latest = jobs.at(-1);
  const batch = latest?.request.idempotency;
  const recent = batch ? jobs.filter(j => j.request.idempotency === batch) : jobs.slice(-1);
  const grid = el('div', 'gen-draw-grid');
  if (pick && !recent.some(j => j.output === pick && genSelected(j))) {
    const current = el('div', 'gen-draw-card is-picked');
    current.append(el('b', '', '✓ 当前选用'), genPreview(pick)); grid.append(current);
  }
  recent.forEach((job, i) => {
    const picked = Boolean(job.output && genSelected(job));
    const item = el('div', 'gen-draw-card' + (picked ? ' is-picked' : ''));
    item.append(el('b', '', '候选 ' + (i + 1) + (picked ? ' · ✓ 已选用' : '')));
    if (job.output) item.append(genPreview(job.output));
    if (job.status !== 'succeeded') item.append(el('p', job.error ? 'gen-error' : 'fine', genPhaseLabel(job) + (job.error ? ' · ' + job.error : '')));
    if (['queued', 'running'].includes(job.status)) item.append(genElapsed(job));
    if (!picked || job.status !== 'succeeded') item.append(genJobActions(job));
    grid.append(item);
  });
  grid.setAttribute('aria-label', '本批候选与当前选择');
  view.replaceChildren(grid);
  if (pending) view.append(el('p', pending.error ? 'gen-error' : 'fine', pending.error || '正在准备本次候选…'));
  if (jobs.length > recent.length) view.append(el('p', 'fine', '更早的候选可在下方「本步骤历史候选」比较和选用。'));
}

function genTaskView(request, asset) {
  const view = el('div', 'gen-task-view');
  view.genRequest = request;
  view.genAsset = asset;
  view.dataset.genTask = genJobKey({ request });
  renderGenTask(view);
  return view;
}

function genSelected(job) {
  if (job.request.kind === 'clone') return gen.draft.voiceId === job.voiceId;
  if (['prepare', 'image'].includes(job.request.kind)) {
    const target = job.request.target;
    if (target === 'base') return gen.draft.base === job.output;
    const [state, side] = target.split(':');
    return gen.draft.actions[state]?.[side] === job.output;
  }
  return gen.project.selected[genJobKey(job)] === job.id;
}

function genTaskName(request) {
  if (request.region) return '基准图 · 局部修改';
  const state = VOICE_SCENES.find(item => item[0] === request.state || item[0] === request.target?.split(':')[0]);
  const target = request.target === 'base' ? '基准图' : request.target?.endsWith(':first') ? '首帧' : request.target?.endsWith(':last') ? '尾帧' : '';
  return [state && state[1], target || (request.target === 'prompt' ? '动作提示词' : GEN_KIND[request.kind])].filter(Boolean).join(' · ');
}

function genTaskStep(request) {
  if (['research', 'design'].includes(request.kind)) return 'identity';
  if (['clone', 'previews', 'speech'].includes(request.kind)) return 'voice';
  return request.target === 'base' || request.kind === 'prepare' ? 'image' : 'actions';
}

function genJobActions(job) {
  const buttons = el('div', 'row');
  if (job.status === 'succeeded' && !job.cancel) {
    if (['research', 'design', 'rewrite'].includes(job.request.kind)) buttons.append(genButton(job.request.target === 'prompt' ? '查看新提示词' : '查看与应用建议', () => genSuggestion(job), true));
    else if (!genSelected(job)) buttons.append(genButton(job.request.target === 'base' ? '选为基准图' : job.request.kind === 'clone' ? '选用这个音色' : ['video', 'process'].includes(job.request.kind) ? '选用这段动画' : '选用这个版本', () => genSelectCandidate(job), true));
  }
  if (['failed', 'needs_review'].includes(job.status) && !job.cancel && (job.original || job.remoteId || job.request.kind === 'process')) buttons.append(genButton('继续查询 / 处理', async () => {
    gen.project = await genJSON('resume', { method: 'POST', json: { id: job.id } });
    renderGenHistory();
    toast('复用原任务继续处理，不重新提交付费生成。');
  }));
  if (['queued', 'running'].includes(job.status) && !job.cancel) buttons.append(genButton('取消任务', async () => {
    gen.project = await genJSON('cancel', { method: 'POST', json: { id: job.id } });
    renderGenHistory();
  }));
  return buttons;
}

function genPhaseLabel(job) {
  if (job.status !== 'running') return GEN_PHASE[job.status] || job.status;
  if (job.phase === 'submitting' && ['image', 'prepare'].includes(job.request.kind)) return '等待绘图服务返回图片';
  return GEN_PHASE[job.phase] || GEN_PHASE.running;
}

function genElapsed(job) {
  const time = el('p', 'fine gen-task-time');
  time.dataset.created = job.created;
  return time;
}

function genStageList(job) {
  const kind = job.request.kind;
  const stages = kind === 'process' ? ['等待', '下载原视频', '导出 GIF', '待选用'] : kind === 'video' ? ['等待', '生成视频', '下载', '导出 GIF', '待选用'] : ['prepare', 'image', 'speech'].includes(kind) ? ['等待', '模型生成', '下载', '待选用'] : ['等待', kind === 'clone' ? '创建音色' : 'AI 生成', '待确认'];
  let current = job.status === 'queued' ? 0 : job.phase === 'downloading' ? 2 : job.phase === 'processing' ? 3 : 1;
  if (kind === 'process' && current > 1) current--;
  if (job.status === 'succeeded') current = stages.length - 1;
  const list = el('ol', 'gen-stage-list');
  list.setAttribute('aria-label', '任务阶段');
  stages.forEach((label, index) => {
    const item = el('li', index < current ? 'done' : index === current ? 'current' : '', label);
    if (index === current) item.setAttribute('aria-current', 'step');
    list.append(item);
  });
  return list;
}

// Trace snapshots advance from queries to evidence/input to reply.
function genTraceStage(job) {
  const trace = job.researchTrace;
  return trace ? [trace.outcomes?.length, Boolean(trace.userInput), typeof trace.reply === 'string'] : null;
}

function genHasResearchDetails(job) {
  return job?.request.kind === 'research' || (job?.request.kind === 'rewrite' && job.request.target === 'prompt');
}

function genResearchDetails(job, location) {
  const box = el('details', 'gen-research-trace gen-snapshot');
  const key = location + '/' + job.id;
  const prefs = gen.traceOpen;
  box.open = prefs.get(key) ?? (location === 'current' && ['failed', 'needs_review'].includes(job.status));
  box.ontoggle = () => { if (box.isConnected) prefs.set(key, box.open); };
  box.append(el('summary', '', '检索与 AI 详情'));
  const trace = job.researchTrace;
  if (!trace) {
    const waiting = ['queued', 'running'].includes(job.status);
    box.append(el('p', 'fine', waiting ? '等待本次任务的检索记录。' : '这次任务未保存检索详情。'));
    return box;
  }
  box.append(el('h5', '', '发给搜索引擎的检索词'));
  const queries = el('ol');
  (trace.queries || []).forEach((q, i) => queries.append(el('li', '', q + ' · ' + (trace.outcomes?.[i] || '等待结果'))));
  box.append(queries);
  if (trace.userInput) {
    let sources;
    try {
      const input = JSON.parse(trace.userInput);
      sources = [...(input.adoptedEvidence || []), ...(input.searchEvidence || [])];
      if (input.adoptedEvidence?.length) box.append(el('p', 'fine', 'P 为第一步已采纳的来源，S 为本次补充检索。'));
    } catch (_) { /* A long transcript may be truncated. */ }
    box.append(el('h5', '', '提交给 AI 的网页摘要'));
    if (Array.isArray(sources)) {
      const list = el('div', 'gen-trace-sources');
      for (const row of sources) {
        const source = el('p');
        const label = row.id + ' · ' + row.title;
        let url;
        try { url = new URL(row.url); } catch (_) {}
        if (url && ['http:', 'https:'].includes(url.protocol)) {
          const link = el('a', '', label);
          link.href = url.href;
          link.target = '_blank';
          link.rel = 'noopener noreferrer';
          source.append(link);
        } else source.append(el('strong', '', label));
        source.append(el('br'), document.createTextNode(row.excerpt));
        list.append(source);
      }
      box.append(list);
    } else box.append(el('p', 'fine', '记录已截断，可在下方用户消息中查看已保存的内容。'));
    box.append(el('h5', '', '发给 AI 的系统提示词'), el('pre', '', trace.system), el('h5', '', '发给 AI 的用户消息'), el('pre', '', trace.userInput));
  }
  box.append(el('h5', '', 'AI 原始答复' + (job.models?.text ? ' · ' + job.models.text : '')));
  if (typeof trace.reply === 'string') box.append(el('pre', '', trace.reply || '（空答复）'));
  else box.append(el('p', 'fine', trace.userInput ? '尚未记录到模型答复。' : '尚未提交给模型。'));
  return box;
}

function renderGenTask(view) {
  if (!view || !gen || !gen.project) return;
  const key = view.dataset.genTask;
  const jobs = gen.project.jobs.filter(job => genJobKey(job) === key);
  const latest = jobs[jobs.length - 1];
  const pending = gen.pending.get(key);
  const activeJobs = jobs.filter(job => ['waiting_voice', 'queued', 'running'].includes(job.status));
  const job = activeJobs[activeJobs.length - 1] || latest;
  const selected = gen.project.jobs.find(item => item.id === gen.project.selected[key]);
  const signature = JSON.stringify([jobs.map(item => [item.id, item.status, item.phase, item.cancel, item.output, item.error, item.voiceId, item.text, genTraceStage(item)]), pending, selected?.id, view.genAsset, gen.draft.base, gen.draft.voiceId, job && genSelected(job), gen.service.workerOnline]);
  if (view.dataset.state === signature) return;
  view.dataset.state = signature;
  const active = Boolean(pending && !pending.error) || activeJobs.length > 0;
  const succeeded = !active && !pending?.error && job?.status === 'succeeded' && !job.cancel;
  view.hidden = !job && !pending && !view.genAsset && !selected;
  if (view.hidden) { view.replaceChildren(); return; }
  view.setAttribute('aria-busy', String(active));
  if (view.genRequest.kind === 'video' || view.genRequest.kind === 'image' && view.genRequest.target.includes(':')) {
    renderGenDraw(view, jobs, pending, selected);
    return;
  }
  const mediaKind = ['image', 'prepare', 'video', 'process', 'speech'].includes(view.genRequest.kind);
  const preview = mediaKind ? genPreview(succeeded && job.output ? job.output : view.genAsset || selected?.output) : null;
  const status = el('div', 'gen-task-status');
  status.setAttribute('role', 'status');
  status.setAttribute('aria-live', 'polite');
  status.setAttribute('aria-atomic', 'true');
  view.setAttribute('aria-busy', String(active));
  view.replaceChildren();
  if (active) {
    const loading = el('div', preview ? 'gen-base-loading' : 'gen-task-loading');
    const spinner = el('span', 'gen-spinner');
    spinner.setAttribute('aria-hidden', 'true');
    loading.append(spinner, el('strong', '', job?.cancel && !pending ? '正在取消…' : pending?.phase === 'estimating' ? '正在准备生成…' : '生成中…'));
    if (preview) preview.append(loading);
    else status.append(loading);
    status.append(el('b', '', pending ? pending.phase === 'estimating' ? '正在保存草稿并计算费用' : '正在提交生成任务' : genPhaseLabel(job)));
    if (job && !pending) status.append(genStageList(job));
    if (activeJobs.length > 1) status.append(el('p', 'fine', activeJobs.length + ' 个候选正在生成，其余结果可在本步骤的历史候选中查看。'));
    if (!gen.service.workerOnline && !pending) status.append(el('p', 'gen-error', '生成服务暂时离线，任务已保留，恢复后继续处理。'));
    status.append(el('p', 'fine', '本页每 5 秒自动更新状态，无需重复提交。也可以稍后重新打开创作台查看。'));
    if (job && !pending) status.append(genJobActions(job));
  } else if (pending?.error) {
    status.append(el('b', 'gen-error', pending.phase === 'estimating' ? '生成准备失败' : '提交失败'), el('p', 'gen-error', pending.error), el('p', 'fine', '如果网络中断，请先刷新任务状态，核对是否已经提交。'));
  } else if (job) {
    if (job.status === 'failed' || job.status === 'needs_review') {
      status.append(el('b', 'gen-error', job.status === 'failed' ? '生成失败' : '生成结果需要核对'), el('p', 'gen-error', job.error || '暂未取得可用结果，请查看本步骤的历史候选。'), el('p', 'fine', job.status === 'needs_review' ? '可能已经产生供应商费用，请先核对或继续查询原任务。' : '请查看失败原因，调整参数后再决定是否重新生成。'), genJobActions(job));
    } else if (job.cancel || job.status === 'cancelled') {
      status.append(el('b', '', '生成已取消'));
    } else if (succeeded) {
      status.append(el('b', '', genSelected(job) ? '生成成功 · 已选用' : ['research', 'design', 'rewrite'].includes(job.request.kind) ? '生成成功 · 请查看并应用建议' : '生成成功 · 请检查并选用'));
      if (job.request.kind === 'clone') status.append(genVoicePreviews(job));
      status.append(genJobActions(job));
    }
    if (jobs.length > 1) status.append(el('p', 'fine', jobs.length + ' 个候选 / 历史版本，可在本步骤下方比较和选用。'));
  } else status.append(el('p', 'fine', mediaKind ? '尚未生成。可以先编辑内容，再提交生成。' : '生成后会在这里显示状态和结果。'));
  if (preview) view.append(preview);
  view.append(status);
  if (genHasResearchDetails(job) && !pending) view.append(genResearchDetails(job, 'current'));
  if (job && active && !pending) {
    view.append(genElapsed(job));
  }
}

function renderGenProgress() {
  if (!gen || !gen.project) return;
  renderGenStepChecks();
  for (const view of document.querySelectorAll('[data-gen-task]')) renderGenTask(view);
  for (const time of document.querySelectorAll('.gen-task-time')) {
    const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(time.dataset.created)) / 1000));
    time.textContent = '提交至今 ' + (seconds >= 60 ? Math.floor(seconds / 60) + ' 分 ' : '') + seconds % 60 + ' 秒（包含排队时间）';
  }
  for (const panel of document.querySelectorAll('[data-voice-previews]')) renderVoicePreviews(panel);
  renderGenActivity();
  renderGenPublishReview();
}

function renderGenActivity() {
  const active = gen.project.jobs.filter(job => ['queued', 'running'].includes(job.status));
  const pending = [...gen.pending].filter(([, value]) => !value.error);
  const root = $('gen-activity');
  const signature = JSON.stringify([active.map(job => [job.id, job.phase, job.cancel]), pending, gen.pollError]);
  if (root.dataset.state === signature) return;
  root.dataset.state = signature;
  root.hidden = !active.length && !pending.length && !gen.pollError;
  if (root.hidden) { root.replaceChildren(); return; }
  root.replaceChildren(el('b', '', active.length || pending.length ? active.length + ' 个任务生成中' + (pending.length ? ' · 正在准备或提交' : '') : '暂无进行中的任务'));
  const items = el('div', 'gen-activity-items');
  for (const job of active) {
    const button = el('button', 'gen-activity-link', genTaskName(job.request) + ' · ' + (job.cancel ? '取消中' : genPhaseLabel(job)));
    button.type = 'button';
    button.addEventListener('click', () => genNavigate(genTaskStep(job.request), job.request.state || job.request.target?.split(':')[0], true));
    items.append(button);
  }
  root.append(items);
  if (gen.pollError) root.append(el('p', 'gen-error', '状态更新失败：' + gen.pollError + '。任务可能仍在后台运行，将自动重试。'));
  else root.append(el('span', 'fine', '每 5 秒自动更新 · 刷新状态不会丢弃编辑内容'));
  const refresh = genButton('刷新任务状态', () => genPollProject(true));
  root.append(refresh);
}

async function genSelectCandidate(job) {
  await genSave();
  gen.project = await genJSON('select', { method: 'POST', json: { id: job.id, key: genJobKey(job), rev: gen.project.rev } });
  gen.draft = genClone(gen.project.draft);
  renderGenForm();
  renderGenHistory();
}

function genUploadButton(text, accept, handler) {
  const label = el('label', 'btn file-btn', text);
  const input = el('input');
  input.type = 'file';
  input.accept = accept;
  input.addEventListener('change', () => { const file = input.files[0]; input.value = ''; if (file) genRun(() => handler(file)); });
  label.append(input);
  return label;
}

async function genUpload(file) {
  if (file.size > MAX_FILE) throw new Error('文件超过 50 MiB，请压缩后再上传。');
  const asset = await genJSON('upload', { method: 'POST', body: file, headers: { 'Content-Type': 'application/octet-stream' } }, '&name=' + encodeURIComponent(file.name));
  gen.project.assets[asset.id] = asset;
  return asset.id;
}

function genAssetURL(id) {
  const session = gen;
  if (!session.urls.has(id)) {
    const request = api(genPath('asset', '&id=' + encodeURIComponent(id))).then(response => response.blob()).then(blob => URL.createObjectURL(blob));
    session.urls.set(id, request);
    request.catch(() => session.urls.delete(id));
  }
  return session.urls.get(id);
}

function genVoicePreviews(job) {
  const panel = el('section', 'gen-voice-previews');
  panel.dataset.voicePreviews = job.id;
  panel.append(el('h4', '', '音色试听'));
  renderVoicePreviews(panel);
  return panel;
}

function renderVoicePreviews(panel) {
  const parent = panel.dataset.voicePreviews;
  const jobs = gen.project.jobs.filter(job => job.previewOf === parent);
  for (const [state, label] of VOICE_SCENES) {
    const job = jobs.filter(item => item.request.state === state).at(-1);
    if (!job) continue;
    let row = panel.querySelector('[data-scene="' + state + '"]');
    if (!row) { row = el('div'); row.dataset.scene = state; panel.append(row); }
    const signature = JSON.stringify([job.id, job.status, job.output, job.error, genSelected(job)]);
    if (row.dataset.state === signature) continue;
    row.dataset.state = signature;
    const line = job.snapshot.actions[state];
    row.replaceChildren(el('b', '', label), el('p', 'fine', line.spokenText || line.text));
    if (job.status === 'succeeded' && job.output) {
      row.append(genPreview(job.output), genSelected(job) ? el('span', 'fine', '已选用这句') : genButton('选用这句', () => genSelectCandidate(job)));
    } else row.append(el('span', 'fine', job.error || genPhaseLabel(job)));
  }
  const retry = panel.querySelector('[data-new-samples]');
  if (jobs.some(job => ['waiting_voice', 'queued', 'running'].includes(job.status))) { retry?.remove(); return; }
  if (!retry) {
    const button = genButton(jobs.length ? '重新生成四句试听' : '用这个音色生成四句试听', () => genPrepare({ kind: 'previews', source: parent, count: 1 }));
    button.dataset.newSamples = '1';
    panel.append(button);
  }
}

function genPreview(id) {
  const box = el('div', 'gen-media checker');
  const asset = id && gen.project.assets[id];
  if (!asset) { box.append(el('span', 'muted', '尚未设置')); return box; }
  const media = el(asset.mime.startsWith('audio/') ? 'audio' : asset.mime.startsWith('video/') ? 'video' : 'img');
  if (media.tagName === 'IMG') media.alt = asset.name;
  else { media.controls = true; media.preload = 'metadata'; }
  const session = gen;
  genAssetURL(id).then(url => { if (session === gen) media.src = url; }).catch(() => { box.replaceChildren(el('p', 'muted', '素材读取失败')); });
  if (media.tagName === 'AUDIO') {
    media.setAttribute('aria-label', '试听');
    box.append(el('span', 'fine', '试听'));
  }
  box.append(media);
  return box;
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

function genJobKey(job) { return ['prepare', 'image'].includes(job.request.kind) ? job.request.target + ':image' : (job.request.state || '') + ':' + (job.request.kind === 'process' ? 'video' : job.request.kind); }

function genParameters(draft, request) {
  const action = draft.actions[request.state] || {};
  if (request.region) return [draft.base];
  const context = [draft.name, draft.work, draft.characterBrief, draft.subject, draft.constraints, draft.profile, draft.sources];
  if (request.kind === 'speech') return [draft.voiceId, action.spokenText?.trim() || action.text?.trim() || gen.service.sampleLines?.[request.state], action.speed || 1];
  if (request.kind === 'research') return [draft.name, draft.work, draft.characterBrief, draft.constraints];
  if (request.kind === 'prepare') return [draft.reference, draft.prepareStyle || '', context, draft.imagePrompt, draft.background];
  if (request.kind === 'video') return [context, action.prompt, action.first, action.linked ? action.first : action.last, draft.background, draft.resolution];
  if (request.kind === 'image') return [context, draft.base, draft.imagePrompt, draft.background, request.target === 'base' ? '' : draft.actions[request.target.split(':')[0]]];
  return draft;
}

function renderGenHistory() {
  if (!gen || !gen.project) return;
  renderGenProgress();
  const jobs = gen.project.jobs.filter(job => job.request.kind !== 'design' && genTaskStep(job.request) === gen.step && (gen.step !== 'actions' && gen.step !== 'voice' || !job.request.state && !job.request.target?.includes(':') || (job.request.state || job.request.target?.split(':')[0]) === gen.action));
  $('gen-history-panel').hidden = jobs.length === 0 || gen.step === 'publish';
  $('gen-task-count').textContent = '本步骤历史候选 · ' + jobs.length + ' 个版本';
  $('gen-cleanup').replaceChildren(genButton('清理未使用素材', genCleanup));
  const root = $('gen-history');
  const signature = JSON.stringify([jobs.map(job => [job.id, job.status, job.phase, job.cancel, job.output, job.original, job.master, job.voiceId, job.error, job.text, job.billing, job.estimateCents, genTraceStage(job)]), gen.project.selected, gen.draft]);
  if (root.dataset.state === signature) return;
  root.dataset.state = signature;
  root.replaceChildren();
  if (!jobs.length) root.append(el('p', 'empty', '还没有生成任务。可以先完成草稿与首尾帧，之后随时继续。'));
  for (const job of [...jobs].reverse()) {
    const key = genJobKey(job);
    const selected = gen.project.selected[key] === job.id;
    const card = el('article', 'gen-job' + (selected ? ' picked' : ''));
    const style = job.request.kind === 'prepare' && PREPARE_STYLES.find(([value]) => value === (job.snapshot?.prepareStyle || ''));
    card.append(el('h4', '', genTaskName(job.request) + (style ? ' · ' + style[1].split(' · ')[0] : '')), el('p', 'fine', new Date(job.created).toLocaleString() + ' · ' + (job.creditCost ? job.creditCost + ' 积分' + (job.billing === 'released' ? ' · 已退还' : ' · 已扣除') : '无积分扣费')));
    const active = ['queued', 'running'].includes(job.status);
    const status = el('p', 'gen-job-status', job.cancel && active ? '取消中（已提交任务可能仍计费）' : selected ? '已选为主版本' : active ? '生成中 · ' + genPhaseLabel(job) : job.status === 'failed' ? '生成失败' : GEN_PHASE[job.status] || job.status);
    if (active) { const spinner = el('span', 'gen-spinner'); spinner.setAttribute('aria-hidden', 'true'); status.prepend(spinner); }
    card.append(status);
    if (active) card.append(genStageList(job));
    if (JSON.stringify(genParameters(gen.draft, job.request)) !== JSON.stringify(genParameters(job.snapshot, job.request))) card.append(el('p', 'fine', '基于旧参数生成；当前草稿已有修改。'));
    if (job.imagePrompt) {
      const details = el('details');
      details.append(el('summary', '', '查看本次绘图提示词'), el('p', 'gen-dossier', job.imagePrompt));
      card.append(details);
    }
    if (job.output) card.append(genPreview(job.output));
    if (job.voiceId && job.status === 'succeeded') card.append(genVoicePreviews(job));
    if (job.error) card.append(el('p', 'gen-error', job.error));
    if (genHasResearchDetails(job)) card.append(genResearchDetails(job, 'history'));
    if (job.text && ['video', 'process'].includes(job.request.kind)) {
      try { for (const note of JSON.parse(job.text).notes || []) card.append(el('p', 'fine', note)); } catch (_) {}
    }
    const buttons = el('div', 'row');
    if (job.status === 'succeeded' && !job.cancel) {
      if (['research', 'design', 'rewrite'].includes(job.request.kind)) buttons.append(genButton('查看与应用建议', () => genSuggestion(job)));
      else buttons.append(genButton(selected ? '再次选用' : '选为主版本', () => genSelectCandidate(job), !selected));
      for (const [id, label] of [[job.output, '下载结果'], [job.original, '原视频'], [job.master, 'PNG 母版']]) if (id) buttons.append(genButton(label, async () => {
        const link = el('a');
        link.download = gen.project.assets[id].name;
        link.href = await genAssetURL(id);
        link.click();
      }));
    }
    if (job.original && job.status !== 'running') buttons.append(genButton('仅重新导出', () => genPrepare({ kind: 'process', state: job.request.state, source: job.original, count: 1 })));
    if (['failed', 'needs_review'].includes(job.status) && !job.cancel && (job.original || job.remoteId || job.request.kind === 'process')) buttons.append(genButton('继续查询 / 处理', async () => {
      gen.project = await genJSON('resume', { method: 'POST', json: { id: job.id } });
      renderGenHistory();
      toast('复用原任务继续处理，不重新提交付费生成。');
    }));
    if (!['waiting_voice', 'running', 'queued'].includes(job.status) && !selected) buttons.append(genButton('删除候选记录', () => genDialog(el('p', '', '删除后不能从此记录恢复参数。删除记录不会退还已消耗的积分，已发布候选会保留。'), genButton('确认删除记录', async () => {
      gen.project = await genJSON('remove', { method: 'POST', json: { id: job.id } });
      $('gen-dialog').close();
      renderGenHistory();
    }))));
    if (job.status === 'queued' || job.status === 'running') buttons.append(genButton('取消任务', async () => {
      gen.project = await genJSON('cancel', { method: 'POST', json: { id: job.id } });
      renderGenHistory();
    }));
    const details = el('details', 'gen-snapshot');
    details.append(el('summary', '', '生成参数与版本恢复'), el('pre', '', JSON.stringify({ request: job.request, models: job.models, draft: job.snapshot, remoteId: job.remoteId, billing: job.billing }, null, 2)), genButton('复制这些参数到草稿', () => {
      const stateKey = job.request.state;
      if (stateKey && job.snapshot.actions[stateKey]) {
        gen.draft.actions[stateKey] = genClone(job.snapshot.actions[stateKey]);
        for (const field of ['name', 'work', 'characterBrief', 'subject', 'constraints', 'profile', 'sources', 'base', 'background', 'resolution', 'fps', 'size', 'similarity', 'voiceId']) gen.draft[field] = job.snapshot[field];
      }
      else gen.draft = genClone(job.snapshot);
      genChanged();
      renderGenForm();
      renderGenHistory();
      toast('参数已复制到草稿，尚未重新生成。');
    }));
    card.append(buttons);
    if (job.request.kind !== 'research') card.append(details);
    root.append(card);
  }
}

function genCleanup() {
  const references = JSON.stringify({ draft: gen.draft, saved: gen.project.draft, jobs: gen.project.jobs });
  const unused = Object.values(gen.project.assets).filter(asset => !references.includes(asset.id));
  const content = el('div', 'gen-cleanup');
  content.append(el('h3', '', '未使用素材'), el('p', 'fine', '仅列出草稿和候选均未引用的文件。删除候选记录后，可在这里清理其素材。'));
  if (!unused.length) content.append(el('p', 'muted', '没有可清理的素材。'));
  for (const asset of unused) {
    const row = el('div', 'row');
    row.append(el('span', '', asset.name + ' · ' + fmtSize(asset.size)), genButton('删除', async () => {
      await genJSON('asset', { method: 'DELETE' }, '&id=' + encodeURIComponent(asset.id));
      delete gen.project.assets[asset.id];
      const cached = gen.urls.get(asset.id);
      if (cached) cached.then(url => URL.revokeObjectURL(url)).catch(() => {});
      gen.urls.delete(asset.id);
      renderGenHistory();
      genCleanup();
    }));
    content.append(row);
  }
  genDialog(content);
}

function genSuggestion(job) {
  const suggestion = JSON.parse(job.text);
  const content = el('div', 'gen-suggestion');
  if (job.request.kind === 'research') {
    content.append(el('h3', '', '角色档案 · 联网查询结果'), el('p', 'gen-dossier', suggestion.profile));
    if (suggestion.uncertainties) content.append(el('p', 'fine', '待核实：' + suggestion.uncertainties));
    content.append(el('b', '', '资料来源'));
    for (const url of suggestion.sources.split('\n').filter(url => /^https?:\/\//i.test(url))) {
      const link = el('a', 'gen-source-link', url);
      link.href = url; link.target = '_blank'; link.rel = 'noopener noreferrer';
      content.append(link);
    }
    if (suggestion.imagePrompt) content.append(el('b', '', '形象设计提示词'), el('p', 'gen-dossier', suggestion.imagePrompt));
    content.append(genButton(suggestion.imagePrompt ? '采纳资料、来源与形象提示词' : '采纳这份资料和来源', () => {
      if (suggestion.imagePrompt) gen.draft.imagePrompt = suggestion.imagePrompt;
      gen.draft.profile = suggestion.profile;
      gen.draft.sources = suggestion.sources;
      genChanged(); $('gen-dialog').close(); renderGenForm(); renderGenHistory();
      toast('已应用到草稿；已有形象、动画和配音保持不变。');
    }, true));
    genDialog(content);
    return;
  }
  const state = job.request.state;
  const proposed = suggestion.actions?.[state];
  const paired = job.request.kind === 'rewrite' && job.request.target === 'prompt' && typeof proposed?.firstPrompt === 'string' && typeof proposed.prompt === 'string';
  content.append(el('h3', '', paired ? '首帧和动画提示词' : 'AI 建议 · 逐项应用'));
  if (job.request.kind === 'rewrite' && suggestion.sources) content.append(el('p', 'fine', '本次采用的联网来源：' + suggestion.sources));
  if (suggestion.uncertainties) content.append(el('p', 'gen-error', '待确认 / 请补充：' + suggestion.uncertainties));
  const suggestionInput = (label, current, proposed) => {
    const section = el('div', 'gen-diff');
    section.append(el('b', '', label), el('p', 'fine', '当前：' + (current || '空')));
    const input = el('textarea');
    input.value = proposed;
    input.rows = 3;
    input.setAttribute('aria-label', label + '建议');
    section.append(input);
    content.append(section);
    return { section, input };
  };
  if (paired) {
    const current = gen.draft.actions[state];
    const first = suggestionInput('首帧提示词', current.firstPrompt, proposed.firstPrompt).input;
    const motion = suggestionInput('动画提示词', current.prompt, proposed.prompt).input;
    content.append(genButton('采用两段提示词', () => {
      if (!first.value.trim() || !motion.value.trim()) return toast('请填写首帧和动画两段提示词。');
      current.firstPrompt = first.value.trim();
      current.prompt = motion.value.trim();
      genChanged();
      $('gen-dialog').close();
      renderGenForm();
      toast('两段提示词已应用到当前动作。');
    }, true));
    genDialog(content);
    return;
  }
  const add = (label, current, proposed, setter) => {
    if (typeof proposed !== 'string') return;
    const { section, input } = suggestionInput(label, current, proposed);
    section.append(genButton(job.request.target === 'prompt' ? '采用这段提示词' : '应用这一项', () => { setter(input.value); if (job.request.target === 'prompt') $('gen-dialog').close(); genChanged(); renderGenForm(); toast('已应用到草稿，其他字段保留。'); }));
  };
  if (job.request.kind === 'design') {
    add('角色资料', gen.draft.profile, suggestion.profile, value => { gen.draft.profile = value; });
    add('资料来源', gen.draft.sources, suggestion.sources, value => { gen.draft.sources = value; });
    add('图片提示词', gen.draft.imagePrompt, suggestion.imagePrompt, value => { gen.draft.imagePrompt = value; });
  }
  for (const [state, label] of STATES) for (const [field, name] of [['description', '动作'], ['prompt', '视频提示词'], ['text', '台词']]) {
    if (job.request.kind === 'rewrite' && (job.request.state !== state || job.request.target === 'prompt' && field !== 'prompt')) continue;
    const action = suggestion.actions && suggestion.actions[state];
    if (action) add(label + ' · ' + name, gen.draft.actions[state][field], action[field], value => { gen.draft.actions[state][field] = value; });
  }
  genDialog(content);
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
