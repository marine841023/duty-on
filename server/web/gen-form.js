'use strict';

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
