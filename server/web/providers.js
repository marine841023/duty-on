'use strict';

let providerSession = 0;
let providerBusy = false;

function resetProviderAdmin() {
  providerSession++;
  providerBusy = false;
  $('provider-settings').hidden = true;
  $('provider-dialog').close();
  $('provider-forms').replaceChildren();
}

async function loadProviderAdmin() {
  const session = ++providerSession;
  $('provider-settings').hidden = true;
  try {
    const result = await (await api('/api/admin/status')).json();
    if (session === providerSession && token) $('provider-settings').hidden = !result.admin;
  } catch (_) {}
}

function providerFieldInput(field, value, keyConfigured) {
  const wrapper = el('label', 'gen-field');
  wrapper.append(el('span', '', field.label));
  let input;
  if (field.key === 'ARK_VISION') {
    input = el('select');
    for (const [optionValue, text] of [['true', '支持（需要模型实际具备此能力）'], ['false', '不支持，只使用文字资料']]) {
      const option = el('option', '', text);
      option.value = optionValue;
      input.append(option);
    }
  } else if (field.key === 'PACKY_IMAGE_MODEL') {
    input = el('select');
    for (const model of ['gpt-image-2.6-flare', 'gpt-image-2.6-sunburst']) {
      const option = el('option', '', model);
      option.value = model;
      input.append(option);
    }
  } else {
    input = el('input');
    input.type = field.secret ? 'password' : 'text';
    input.autocomplete = 'off';
    input.spellcheck = false;
    input.maxLength = 4096;
    if (field.secret) input.placeholder = keyConfigured ? '已配置；留空保留原密钥' : '尚未配置';
  }
  input.name = field.key;
  input.value = field.secret ? '' : value || '';
  wrapper.append(input);
  return wrapper;
}

async function renderProviderForms() {
  const session = providerSession;
  const result = await (await api('/api/admin/providers')).json();
  if (session !== providerSession || !token || !$('provider-dialog').open) return;
  const forms = [];
  for (const provider of result.providers) {
    const definition = provider.definition;
    const form = el('form', 'gen-step provider-form');
    const heading = el('div', 'gen-step-head');
    const link = el('a', '', definition.name + ' ↗');
    link.href = definition.url;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    heading.append(link, el('span', 'badge', provider.keyConfigured ? '密钥已配置 · ' + provider.keySource : '密钥未配置'));
    const fields = el('div', 'gen-two');
    for (const field of definition.fields) fields.append(providerFieldInput(field, provider.values[field.key], provider.keyConfigured));
    const clear = el('label', 'gen-check');
    const checkbox = el('input');
    checkbox.type = 'checkbox';
    clear.append(checkbox, document.createTextNode('清除已保存密钥并停用此平台'));
    const row = el('div', 'provider-actions');
    const save = el('button', 'btn btn-ink', '保存参数');
    save.type = 'submit';
    row.append(save);
    const message = el('p', 'fine');
    message.setAttribute('role', 'status');
    form.addEventListener('submit', event => {
      event.preventDefault();
      const values = Object.fromEntries(definition.fields.map(field => [field.key, form.elements.namedItem(field.key).value]));
      for (const field of definition.fields) if (field.secret) form.elements.namedItem(field.key).value = '';
      providerOperation(async () => {
        await api('/api/admin/providers?provider=' + encodeURIComponent(definition.id), { method: 'PUT', json: { rev: result.rev, values, clearKey: checkbox.checked } });
        if (session !== providerSession) return;
        await renderProviderForms();
        toast('参数已加密保存，新领取的任务会使用新配置。');
      }, message);
    });
    if (definition.id === 'ark') {
      const test = el('button', 'btn', '测试已保存配置');
      test.type = 'button';
      test.addEventListener('click', () => providerOperation(async () => {
        message.textContent = '正在测试，最多约 45 秒…';
        const tested = await (await api('/api/admin/providers/test?provider=ark', { method: 'POST' })).json();
        if (session === providerSession) message.textContent = tested.message;
      }, message));
      row.append(test);
    }
    if (definition.id === 'packy') form.append(el('p', 'fine', '与 packy-imagegen 绘画技能使用相同的 Key 和 API 地址。默认 flare；有参考图时调用图片编辑，无参考图时调用图片生成。当前按每张 1 积分预估，切换模型前请核对实际价格。'));
    if (definition.id === 'aliyun') form.append(el('p', 'fine', '默认图片模型 qwen-image-3.0-pro 与语音共用百炼 Key。通用 TTS 模型不直接复用 CosyVoice 音色；备选语音模型先记录，接入后再启用。'));
    form.append(heading, fields, clear, row, message);
    forms.push(form);
  }
  $('provider-forms').replaceChildren(...forms);
}

async function providerOperation(task, message) {
  if (providerBusy) return;
  const session = providerSession;
  providerBusy = true;
  const controls = [...$('provider-dialog').querySelectorAll('input, select, button'), $('logout')];
  controls.forEach(control => { control.disabled = true; });
  try { await task(); }
  catch (error) { if (session === providerSession) message.textContent = error.message + (error.status === 409 ? '，关闭后重新打开参数页。' : ''); }
  finally {
    if (session === providerSession) {
      providerBusy = false;
      controls.forEach(control => { control.disabled = false; });
    }
  }
}

$('provider-settings').addEventListener('click', async () => {
  $('provider-dialog').showModal();
  $('provider-forms').replaceChildren(el('p', 'muted', '正在读取参数…'));
  try { await renderProviderForms(); }
  catch (error) { $('provider-forms').replaceChildren(el('p', 'muted', error.message)); }
});
$('provider-close').addEventListener('click', () => $('provider-dialog').close());
$('provider-dialog').addEventListener('cancel', event => { if (providerBusy) event.preventDefault(); });
$('provider-dialog').addEventListener('close', () => { providerSession++; $('provider-forms').replaceChildren(); });
