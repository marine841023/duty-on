'use strict';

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
