'use strict';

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
