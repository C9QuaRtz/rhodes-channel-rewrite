(function () {
  'use strict';

  const EMOJIS = JSON.parse(document.getElementById('emoji-data').textContent);
  const EMOJI_BY_CODE = new Map(EMOJIS.map(function (e) { return [e.code, e]; }));
  const VALID_EMOJI_CODES = new Set(EMOJIS.map(function (e) { return e.code; }));
  const ID_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-';
  const MAX_RICH_DEPTH = 16;
  const PASSTHROUGH_MIMES = new Set(['image/png', 'image/jpeg', 'image/webp', 'image/gif']);
  const EXT_MIME = {
    png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', jfif: 'image/jpeg',
    pjpeg: 'image/jpeg', pjp: 'image/jpeg', webp: 'image/webp', gif: 'image/gif',
    apng: 'image/png', bmp: 'image/bmp', avif: 'image/avif', svg: 'image/svg+xml',
    ico: 'image/x-icon', tif: 'image/tiff', tiff: 'image/tiff', heic: 'image/heic', heif: 'image/heif'
  };
  const COLOR_PRESETS = ['#0098dc', '#5e5e5e', '#ff4d4f', '#ff9f00', '#00a870', '#8a5cf6'];
  const UNSAFE_RE = /^[A-Za-z0-9_-]{2,64}$/;

  // Build Unicode -> supported emoji code map. Normalize variation selectors and skin tones.
  function normalizeEmojiKey(value) {
    return String(value)
      .replace(/[\uFE0E\uFE0F]/g, '')
      .replace(/[\u{1F3FB}-\u{1F3FF}]/gu, '');
  }
  const UNICODE_TO_CODE = new Map();
  EMOJIS.forEach(function (item) {
    (item.unicode || []).forEach(function (u) {
      UNICODE_TO_CODE.set(normalizeEmojiKey(u), item.code);
      UNICODE_TO_CODE.set(u, item.code);
    });
  });
  const UNICODE_KEYS = Array.from(new Set(UNICODE_TO_CODE.keys())).sort(function (a, b) {
    return b.length - a.length;
  });

  // ---------- small utilities ----------
  function uid() {
    return Math.random().toString(36).slice(2) + Date.now().toString(36) + Math.random().toString(36).slice(2, 6);
  }
  function randomId(len) {
    const bytes = new Uint8Array(len || 20);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (let i = 0; i < bytes.length; i += 1) bytes[i] = Math.floor(Math.random() * 256);
    }
    let out = '';
    for (let i = 0; i < bytes.length; i += 1) out += ID_ALPHABET[bytes[i] % ID_ALPHABET.length];
    return out;
  }
  function pad2(n) { return String(n).padStart(2, '0'); }
  function toLocalInputValue(date) {
    return date.getFullYear() + '-' + pad2(date.getMonth() + 1) + '-' + pad2(date.getDate()) +
      'T' + pad2(date.getHours()) + ':' + pad2(date.getMinutes());
  }
  function toIsoWithOffset(date) {
    const offset = -date.getTimezoneOffset();
    const sign = offset >= 0 ? '+' : '-';
    const abs = Math.abs(offset);
    return date.getFullYear() + '-' + pad2(date.getMonth() + 1) + '-' + pad2(date.getDate()) +
      'T' + pad2(date.getHours()) + ':' + pad2(date.getMinutes()) + ':' + pad2(date.getSeconds()) +
      sign + pad2(Math.floor(abs / 60)) + ':' + pad2(abs % 60);
  }
  function formatTime(ts) {
    const d = new Date(ts);
    if (isNaN(d.getTime())) return '时间无效';
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) +
      ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }
  function formatBytes(bytes) {
    if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return (bytes / 1024 / 1024).toFixed(2) + ' MB';
  }
  function base64Size(b64) {
    if (!b64) return 0;
    let padding = 0;
    if (b64.endsWith('==')) padding = 2;
    else if (b64.endsWith('=')) padding = 1;
    return Math.max(0, Math.floor(b64.length * 3 / 4) - padding);
  }
  function escapeHtml(value) {
    return String(value == null ? '' : value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }
  function escapeAttr(value) { return escapeHtml(value); }

  // ---------- rich text parser ----------
  const RE_EMOJI = /^:([a-zA-Z0-9_-]{2,32}):/;
  const RE_COLOR = /^\[c=(#[0-9a-fA-F]{3,6})\]([\s\S]*?)\[\/c\]/;
  const RE_BOLD = /^\*\*([\s\S]*?)\*\*/;
  const RE_STRIKE = /^~~([\s\S]*?)~~/;
  const RE_CENTER_LINE = /^\[center\]([\s\S]*)\[\/center\]$/;
  const RE_CENTER_GLOBAL = /^\[center\]([\s\S]*)\[\/center\]$/;

  function applyTokenStyle(tokens, style) {
    return tokens.map(function (token) {
      if (token.type !== 'text') return token;
      return {
        type: 'text',
        text: token.text,
        bold: style.bold !== undefined && style.bold !== null ? style.bold : token.bold,
        strikethrough: style.strikethrough !== undefined && style.strikethrough !== null ? style.strikethrough : token.strikethrough,
        color: token.color !== undefined && token.color !== null ? token.color : (style.color || null)
      };
    });
  }

  function tokenizeRich(text, depth) {
    const level = depth || 0;
    if (level >= MAX_RICH_DEPTH) {
      return text ? [{ type: 'text', text: text, bold: false, strikethrough: false, color: null }] : [];
    }
    const out = [];
    let i = 0;
    while (i < text.length) {
      const rest = text.slice(i);
      let m;
      m = rest.match(RE_EMOJI);
      if (m) {
        out.push({ type: 'emoji', code: m[1] });
        i += m[0].length;
        continue;
      }
      m = rest.match(RE_COLOR);
      if (m) {
        out.push.apply(out, applyTokenStyle(tokenizeRich(m[2], level + 1), { color: m[1] }));
        i += m[0].length;
        continue;
      }
      m = rest.match(RE_BOLD);
      if (m) {
        out.push.apply(out, applyTokenStyle(tokenizeRich(m[1], level + 1), { bold: true }));
        i += m[0].length;
        continue;
      }
      m = rest.match(RE_STRIKE);
      if (m) {
        out.push.apply(out, applyTokenStyle(tokenizeRich(m[1], level + 1), { strikethrough: true }));
        i += m[0].length;
        continue;
      }
      let next = -1;
      ['**', '~~', '[c=', '[/c]', ':'].forEach(function (marker) {
        const idx = text.indexOf(marker, i + 1);
        if (idx !== -1 && (next === -1 || idx < next)) next = idx;
      });
      const end = next === -1 ? text.length : next;
      out.push({ type: 'text', text: text.slice(i, end), bold: false, strikethrough: false, color: null });
      i = end;
    }
    return out;
  }

  function parseRich(text) {
    return String(text == null ? '' : text).split('\n').map(function (line) {
      const m = line.match(RE_CENTER_LINE);
      const centered = !!m;
      const inner = m ? m[1] : line;
      return { centered: centered, tokens: tokenizeRich(inner, 0) };
    });
  }

  function renderRichHtml(text) {
    return parseRich(text).map(function (line) {
      const inner = line.tokens.map(function (token) {
        if (token.type === 'text') {
          const classes = [];
          if (token.bold) classes.push('rt-bold');
          if (token.strikethrough) classes.push('rt-strike');
          const style = token.color ? ' style="color:' + escapeAttr(token.color) + '"' : '';
          return '<span class="' + classes.join(' ') + '"' + style + '>' + escapeHtml(token.text) + '</span>';
        }
        const emoji = EMOJI_BY_CODE.get(token.code);
        if (emoji) {
          return '<span class="rt-emoji-code" title=":' + escapeAttr(token.code) + ':">:' + escapeHtml(token.code) + ':</span>';
        }
        return '<span class="rt-emoji-fallback">[' + escapeHtml(token.code) + ']</span>';
      }).join('');
      const content = inner || '<br>';
      return '<div class="rt-line' + (line.centered ? ' rt-center' : '') + '">' + content + '</div>';
    }).join('');
  }

  // Protect literal ":abc:" text that is not a known emoji code.
  function analyzeLiteralCodes(text) {
    const source = String(text == null ? '' : text);
    let out = '';
    let count = 0;
    let i = 0;
    while (i < source.length) {
      if (source[i] === ':') {
        const m = source.slice(i).match(/^:([a-zA-Z0-9_-]{2,32}):/);
        if (m) {
          if (VALID_EMOJI_CODES.has(m[1])) {
            out += m[0];
          } else {
            out += ':\u200B' + m[1] + ':';
            count += 1;
          }
          i += m[0].length;
          continue;
        }
      }
      out += source[i];
      i += 1;
    }
    return { text: out, count: count };
  }

  function convertClusterToCode(cluster) {
    const key = normalizeEmojiKey(cluster);
    if (UNICODE_TO_CODE.has(key)) return ':' + UNICODE_TO_CODE.get(key) + ':';
    if (UNICODE_TO_CODE.has(cluster)) return ':' + UNICODE_TO_CODE.get(cluster) + ':';
    return cluster;
  }

  function convertUnicodeEmoji(text) {
    const source = String(text == null ? '' : text);
    let count = 0;
    let out = '';
    if (typeof Intl !== 'undefined' && Intl.Segmenter) {
      const segmenter = new Intl.Segmenter('zh', { granularity: 'grapheme' });
      const segments = Array.from(segmenter.segment(source), function (s) { return s.segment; });
      out = segments.map(function (segment) {
        const converted = convertClusterToCode(segment);
        if (converted !== segment) count += 1;
        return converted;
      }).join('');
    } else {
      let i = 0;
      while (i < source.length) {
        let matched = false;
        for (let k = 0; k < UNICODE_KEYS.length; k += 1) {
          const key = UNICODE_KEYS[k];
          if (key && source.startsWith(key, i)) {
            out += ':' + UNICODE_TO_CODE.get(key) + ':';
            i += key.length;
            count += 1;
            matched = true;
            break;
          }
        }
        if (!matched) {
          const cp = source.codePointAt(i);
          const ch = String.fromCodePoint(cp);
          out += ch;
          i += ch.length;
        }
      }
    }
    return { text: out, count: count };
  }

  // ---------- state ----------
  const POST_MODES = ['insert', 'replace', 'replaceById'];
  const state = {
    posts: [],
    selectedKey: null,
    autoEmoji: true
  };
  let emojiPickerOpen = false;
  let isComposing = false;
  let toastTimer = null;

  function createEmptyPost() {
    const now = new Date();
    return {
      key: uid(),
      id: randomId(21),
      timeLocal: toLocalInputValue(now),
      timestamp: now.getTime(),
      mode: 'insert',
      index: 0,
      replacePostId: '',
      authorName: '',
      customNameColor: false,
      authorNameColor: null,
      avatar: null,
      content: '',
      images: []
    };
  }

  function selectedPost() {
    if (!state.selectedKey) return null;
    return state.posts.find(function (p) { return p.key === state.selectedKey; }) || null;
  }
  function normalizeMode(mode, replacePostId) {
    if (POST_MODES.indexOf(mode) !== -1) return mode;
    return (replacePostId && String(replacePostId).trim()) ? 'replaceById' : 'insert';
  }
  function postMode(post) {
    return normalizeMode(post.mode, post.replacePostId);
  }
  function postIndex(post) {
    return (Number.isInteger(post.index) && post.index >= 0) ? post.index : null;
  }
  function modeBadge(post) {
    const mode = postMode(post);
    if (mode === 'replaceById') return { cls: 'replace', text: '按ID替换' };
    const idx = postIndex(post);
    const idxText = idx === null ? '?' : String(idx);
    if (mode === 'replace') return { cls: 'replace', text: '替换 #' + idxText };
    return { cls: 'new', text: '插入 #' + idxText };
  }
  function insertGroups() {
    const groups = new Map();
    state.posts.forEach(function (post, order) {
      if (postMode(post) !== 'insert') return;
      const idx = postIndex(post);
      const key = idx === null ? 0 : idx;
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push({ post: post, order: order });
    });
    return Array.from(groups.keys()).sort(function (a, b) { return a - b; }).map(function (idx) {
      const posts = groups.get(idx).sort(function (a, b) {
        const ta = Number.isFinite(a.post.timestamp) ? a.post.timestamp : -Infinity;
        const tb = Number.isFinite(b.post.timestamp) ? b.post.timestamp : -Infinity;
        if (tb !== ta) return tb - ta;
        return a.order - b.order;
      }).map(function (entry) { return entry.post; });
      return { index: idx, posts: posts };
    });
  }
  function replaceByIdPosts() {
    return state.posts.filter(function (post) { return postMode(post) === 'replaceById'; });
  }
  function replaceByIndexPosts() {
    return state.posts
      .map(function (p, order) { return { post: p, order: order }; })
      .filter(function (entry) { return postMode(entry.post) === 'replace'; })
      .sort(function (a, b) { return (a.post.index || 0) - (b.post.index || 0) || a.order - b.order; })
      .map(function (entry) { return entry.post; });
  }

  // ---------- toast ----------
  function showToast(message, kind) {
    const el = document.getElementById('toast');
    if (!el) return;
    el.textContent = message;
    el.className = 'toast show' + (kind ? ' ' + kind : '');
    if (toastTimer) window.clearTimeout(toastTimer);
    toastTimer = window.setTimeout(function () {
      el.className = 'toast';
    }, kind === 'error' ? 4200 : 2600);
  }

  // ---------- image helpers ----------
  function readFileAsDataURL(file) {
    return new Promise(function (resolve, reject) {
      const reader = new FileReader();
      reader.onload = function () { resolve(String(reader.result)); };
      reader.onerror = function () { reject(new Error('读取文件失败')); };
      reader.readAsDataURL(file);
    });
  }
  function splitDataUrl(dataUrl) {
    const idx = dataUrl.indexOf(',');
    if (idx < 0) throw new Error('无效的 Data URL');
    const header = dataUrl.slice(0, idx);
    const payload = dataUrl.slice(idx + 1);
    const mime = header.replace(/^data:/, '').split(';')[0] || 'application/octet-stream';
    if (/;base64$/i.test(header)) return { mime: mime, data: payload };
    const binary = decodeURIComponent(payload);
    const bytes = new TextEncoder().encode(binary);
    let bin = '';
    bytes.forEach(function (b) { bin += String.fromCharCode(b); });
    return { mime: mime, data: btoa(bin) };
  }
  function loadImage(src) {
    return new Promise(function (resolve, reject) {
      const img = new Image();
      img.onload = function () { resolve(img); };
      img.onerror = function () { reject(new Error('无法解码图片')); };
      img.src = src;
    });
  }
  function inferMime(file) {
    let mime = (file.type || '').toLowerCase();
    mime = normalizeMime(mime);
    if (!mime || mime === 'application/octet-stream') {
      const ext = (file.name.split('.').pop() || '').toLowerCase();
      mime = normalizeMime(EXT_MIME[ext] || mime || 'application/octet-stream');
    }
    return mime;
  }
  function normalizeMime(mime) {
    const lower = String(mime || '').toLowerCase();
    if (lower === 'image/jpg' || lower === 'image/pjpeg') return 'image/jpeg';
    if (lower === 'image/apng' || lower === 'image/x-png') return 'image/png';
    return lower;
  }
  async function buildAssetFromFile(file) {
    if (!file || file.size === 0) throw new Error('空文件');
    const hintMime = inferMime(file);
    const dataUrl = await readFileAsDataURL(file);
    const parts = splitDataUrl(dataUrl);
    const originalMime = normalizeMime(hintMime.startsWith('image/') ? hintMime : parts.mime);
    if (!originalMime.startsWith('image/')) throw new Error('不是图片文件');
    let img;
    try {
      img = await loadImage(dataUrl);
    } catch (e) {
      throw new Error('浏览器无法解码该图片');
    }
    let width = img.naturalWidth || img.width || 0;
    let height = img.naturalHeight || img.height || 0;
    if (originalMime === 'image/svg+xml' && (!width || !height)) {
      width = width || 1000;
      height = height || 1000;
    }
    if (!width || !height) throw new Error('无法读取图片尺寸');
    let outMime = originalMime;
    let base64 = parts.data;
    let converted = false;
    if (!PASSTHROUGH_MIMES.has(originalMime)) {
      const maxDim = 8192;
      const scale = Math.min(1, maxDim / Math.max(width, height));
      const cw = Math.max(1, Math.round(width * scale));
      const ch = Math.max(1, Math.round(height * scale));
      const canvas = document.createElement('canvas');
      canvas.width = cw;
      canvas.height = ch;
      const ctx = canvas.getContext('2d');
      if (!ctx) throw new Error('浏览器不支持图片转换');
      try {
        ctx.drawImage(img, 0, 0, cw, ch);
        const png = splitDataUrl(canvas.toDataURL('image/png'));
        base64 = png.data;
        outMime = 'image/png';
        width = cw;
        height = ch;
        converted = true;
      } catch (e) {
        throw new Error('该图片无法转换为 PNG（可能格式不支持或尺寸过大）');
      }
    }
    return {
      key: uid(),
      mime: outMime,
      data: base64,
      dataUrl: 'data:' + outMime + ';base64,' + base64,
      width: width,
      height: height,
      name: file.name || '图片',
      size: converted ? base64Size(base64) : file.size,
      converted: converted
    };
  }
  async function assetFromConfig(obj, fallbackName) {
    if (!obj || typeof obj !== 'object') throw new Error('缺少图片字段');
    let mime = normalizeMime(obj.mime || '');
    let data = typeof obj.data === 'string' ? obj.data : '';
    if (!data) throw new Error('缺少图片 data');
    if (data.indexOf('data:') === 0) {
      const parts = splitDataUrl(data);
      data = parts.data;
      if (!mime) mime = normalizeMime(parts.mime);
    }
    if (!mime.startsWith('image/')) throw new Error('图片 mime 无效');
    const dataUrl = 'data:' + mime + ';base64,' + data;
    let width = Number(obj.width);
    let height = Number(obj.height);
    if (!(width > 0) || !(height > 0)) {
      try {
        const img = await loadImage(dataUrl);
        width = img.naturalWidth || img.width || 0;
        height = img.naturalHeight || img.height || 0;
      } catch (e) {
        throw new Error('无法解码图片');
      }
    }
    if (!(width > 0) || !(height > 0)) throw new Error('无法读取图片尺寸');
    return {
      key: uid(),
      mime: mime,
      data: data,
      dataUrl: dataUrl,
      width: width,
      height: height,
      name: fallbackName || '图片',
      size: base64Size(data),
      converted: false
    };
  }

  // ---------- validation ----------
  function validateState() {
    const errors = [];
    const warnings = [];
    if (!state.posts.length) errors.push('至少添加一条帖子');
    const seenIds = new Map();
    const seenTargets = new Map();
    const seenReplaceIndexes = new Map();
    let totalBase64 = 0;
    state.posts.forEach(function (post, index) {
      const label = '帖子 ' + (index + 1);
      const mode = postMode(post);
      if (!post.authorName.trim()) errors.push(label + '：缺少发帖人昵称');
      if (!post.avatar) errors.push(label + '：缺少头像');
      if (!post.images.length) errors.push(label + '：至少需要 1 张配图');
      if (!Number.isFinite(post.timestamp)) errors.push(label + '：发帖时间无效');
      if (!/^[A-Za-z0-9_-]{21}$/.test(post.id)) errors.push(label + '：内部 ID 格式错误（需 21 位）');
      if (seenIds.has(post.id)) errors.push(label + '：内部 ID 与帖子 ' + (seenIds.get(post.id) + 1) + ' 重复');
      else seenIds.set(post.id, index);

      if (mode === 'replaceById') {
        const replaceId = post.replacePostId.trim();
        if (!replaceId) {
          errors.push(label + '：按官方 ID 替换时必须填写官方帖子 ID');
        } else if (!UNSAFE_RE.test(replaceId)) {
          errors.push(label + '：替换目标 ID 格式无效');
        } else {
          if (seenTargets.has(replaceId)) errors.push(label + '：替换目标 ID 与帖子 ' + (seenTargets.get(replaceId) + 1) + ' 重复');
          else seenTargets.set(replaceId, index);
          if (replaceId.length !== 21) {
            warnings.push(label + '：替换目标 ID 不是常见的 21 位长度，请确认');
          }
        }
      } else {
        const idx = postIndex(post);
        if (idx === null) {
          errors.push(label + '：索引编号必须是非负整数');
        } else if (mode === 'replace') {
          if (seenReplaceIndexes.has(idx)) {
            errors.push(label + '：索引 #' + idx + ' 已被帖子 ' + (seenReplaceIndexes.get(idx) + 1) + ' 用于替换');
          } else {
            seenReplaceIndexes.set(idx, index);
          }
        }
      }
      const analysis = analyzeLiteralCodes(post.content || '');
      if (analysis.count > 0) {
        warnings.push(label + '：' + analysis.count + ' 处非官方 :代码: 字面文本将在导出时加零宽空格保护');
      }
      if (post.avatar) totalBase64 += post.avatar.data.length;
      post.images.forEach(function (img) { totalBase64 += img.data.length; });
    });
    if (totalBase64 > 20 * 1024 * 1024) {
      warnings.push('配置体积约 ' + formatBytes(Math.floor(totalBase64 * 3 / 4)) + '（含 base64），页面加载可能较慢');
    }
    return { errors: errors, warnings: warnings };
  }

  function buildConfig() {
    return {
      version: 1,
      kind: 'rhodes-posts',
      exportedAt: new Date().toISOString(),
      placement: { officialIndex: 0 },
      posts: state.posts.map(function (post) {
        const ts = Number.isFinite(post.timestamp) ? post.timestamp : Date.parse(post.timeLocal);
        const color = post.customNameColor && /^#[0-9a-fA-F]{6}$/.test(post.authorNameColor || '') ? post.authorNameColor : null;
        const mode = postMode(post);
        const idx = mode === 'replaceById' ? null : postIndex(post);
        return {
          id: post.id,
          mode: mode,
          index: idx,
          time: toIsoWithOffset(new Date(ts)),
          timestamp: ts,
          replacePostId: mode === 'replaceById' ? (post.replacePostId.trim() || null) : null,
          author: {
            name: post.authorName.trim(),
            nameColor: color,
            avatar: {
              mime: post.avatar.mime,
              data: post.avatar.data
            }
          },
          content: analyzeLiteralCodes(post.content || '').text,
          images: post.images.map(function (img) {
            return { mime: img.mime, data: img.data, width: img.width, height: img.height };
          })
        };
      })
    };
  }

  // ---------- sidebar rendering ----------
  function renderPostList() {
    const list = document.getElementById('postList');
    const count = document.getElementById('postCount');
    if (count) count.textContent = String(state.posts.length);
    if (!list) return;
    if (!state.posts.length) {
      list.innerHTML = '<div class="empty-hint">还没有帖子，点击“新增帖子”开始。</div>';
      return;
    }
    const errors = validateState().errors;
    list.innerHTML = state.posts.map(function (post, index) {
      const selected = post.key === state.selectedKey;
      const mode = postMode(post);
      const badge = modeBadge(post);
      const cover = post.images[0];
      const thumb = cover
        ? '<img src="' + cover.dataUrl + '" alt="封面">'
        : '<span>无图</span>';
      const postErrors = errors.some(function (e) { return e.indexOf('帖子 ' + (index + 1) + '：') === 0; });
      const name = post.authorName.trim() || '未命名帖子';
      return (
        '<div class="post-item' + (selected ? ' selected' : '') + '" data-key="' + escapeAttr(post.key) + '">' +
          '<div class="post-thumb">' + thumb + '</div>' +
          '<div class="post-meta">' +
            '<div class="post-title">' +
              '<span class="post-title-name">' + escapeHtml(name) + '</span>' +
              '<span class="badge ' + badge.cls + '">' + escapeHtml(badge.text) + '</span>' +
              (postErrors ? '<span class="badge error">待完善</span>' : '') +
            '</div>' +
            '<div class="post-sub">' +
              (mode === 'insert' ? escapeHtml(formatTime(post.timestamp)) + ' · ' : '') +
              post.images.length + ' 图' +
              (mode === 'replaceById' ? ' · → ' + escapeHtml(post.replacePostId.trim().slice(0, 12)) + (post.replacePostId.trim().length > 12 ? '…' : '') : '') +
            '</div>' +
          '</div>' +
          '<div class="post-item-actions">' +
            '<button type="button" data-act="up" title="上移" ' + (index === 0 ? 'disabled' : '') + '>↑</button>' +
            '<button type="button" data-act="down" title="下移" ' + (index === state.posts.length - 1 ? 'disabled' : '') + '>↓</button>' +
            '<button type="button" data-act="dup" title="复制">⧉</button>' +
            '<button type="button" data-act="del" title="删除">✕</button>' +
          '</div>' +
        '</div>'
      );
    }).join('');
  }

  function updateSidebarItem(post) {
    const index = state.posts.indexOf(post);
    if (index < 0) return;
    const item = document.querySelector('.post-item[data-key="' + post.key + '"]');
    if (!item) {
      renderPostList();
      return;
    }
    const errors = validateState().errors;
    const postErrors = errors.some(function (e) { return e.indexOf('帖子 ' + (index + 1) + '：') === 0; });
    const mode = postMode(post);
    const badge = modeBadge(post);
    const title = item.querySelector('.post-title');
    if (title) {
      title.innerHTML =
        '<span class="post-title-name">' + escapeHtml(post.authorName.trim() || '未命名帖子') + '</span>' +
        '<span class="badge ' + badge.cls + '">' + escapeHtml(badge.text) + '</span>' +
        (postErrors ? '<span class="badge error">待完善</span>' : '');
    }
    const sub = item.querySelector('.post-sub');
    if (sub) {
      const rid = post.replacePostId.trim();
      sub.textContent =
        (mode === 'insert' ? formatTime(post.timestamp) + ' · ' : '') +
        post.images.length + ' 图' +
        (mode === 'replaceById' ? ' · → ' + rid.slice(0, 12) + (rid.length > 12 ? '…' : '') : '');
    }
  }

  function renderOrderPreview() {
    const el = document.getElementById('orderPreview');
    if (!el) return;
    const inserts = insertGroups();
    const replaceByIdIndex = new Map();
    replaceByIndexPosts().forEach(function (post) {
      const idx = postIndex(post);
      if (idx !== null && !replaceByIdIndex.has(idx)) replaceByIdIndex.set(idx, post);
    });
    const allIndexes = new Set();
    inserts.forEach(function (group) { allIndexes.add(group.index); });
    replaceByIdIndex.forEach(function (_post, idx) { allIndexes.add(idx); });
    const sortedIndexes = Array.from(allIndexes).sort(function (a, b) { return a - b; });
    const byId = replaceByIdPosts();
    let html = '';
    if (!sortedIndexes.length && !byId.length) {
      html += '<div class="order-empty">还没有配置插入或替换操作</div>';
    }
    sortedIndexes.forEach(function (idx) {
      const group = inserts.find(function (g) { return g.index === idx; });
      const replaced = replaceByIdIndex.get(idx);
      const parts = [];
      if (group) parts.push('插入 ' + group.posts.length + ' 条');
      if (replaced) parts.push('替换官方第 ' + (idx + 1) + ' 条');
      html += '<div class="order-group"><div class="order-label">索引 #' + idx + ' · ' + parts.join(' + ') + '</div><ul class="order-list">';
      if (group) {
        group.posts.forEach(function (p) {
          html += '<li>插入：' + escapeHtml(p.authorName.trim() || '未命名帖子') + ' <span>' + escapeHtml(formatTime(p.timestamp)) + '</span></li>';
        });
      }
      if (replaced) {
        html += '<li>替换官方第 ' + (idx + 1) + ' 条：' + escapeHtml(replaced.authorName.trim() || '未命名帖子') + ' <span>保留官方 ID</span></li>';
      }
      html += '</ul></div>';
    });
    if (byId.length) {
      html += '<div class="order-group"><div class="order-label">按官方帖子 ID 替换（忽略索引）</div><ul class="order-list">';
      byId.forEach(function (p) {
        html += '<li>' + escapeHtml(p.authorName.trim() || '未命名帖子') + ' <span>→ ' + escapeHtml(p.replacePostId.trim()) + '</span></li>';
      });
      html += '</ul></div>';
    }
    el.innerHTML = html;
  }

  function renderValidation() {
    const box = document.getElementById('validationBox');
    if (!box) return;
    const result = validateState();
    box.innerHTML =
      result.errors.map(function (e) { return '<div class="v-item error">✕ ' + escapeHtml(e) + '</div>'; }).join('') +
      result.warnings.map(function (w) { return '<div class="v-item warn">⚠ ' + escapeHtml(w) + '</div>'; }).join('');
  }

  function renderAll() {
    renderPostList();
    renderOrderPreview();
    renderEditor();
  }

  // ---------- editor rendering ----------
  function renderAvatarPreview() {
    const post = selectedPost();
    const preview = document.getElementById('avatarPreview');
    if (!preview || !post) return;
    preview.innerHTML = post.avatar
      ? '<img src="' + post.avatar.dataUrl + '" alt="头像">'
      : '<span>头像</span>';
    const info = document.getElementById('avatarInfo');
    if (info) {
      info.textContent = post.avatar
        ? (post.avatar.width + '×' + post.avatar.height + ' · ' + formatBytes(post.avatar.size) + (post.avatar.converted ? ' · 已转 PNG' : ''))
        : '未选择头像（必填）';
    }
    const removeBtn = document.getElementById('btnRemoveAvatar');
    if (removeBtn) removeBtn.disabled = !post.avatar;
  }

  function renderImageList() {
    const el = document.getElementById('imageList');
    const post = selectedPost();
    if (!el || !post) return;
    if (!post.images.length) {
      el.innerHTML = '<div class="empty-hint">还没有配图，至少添加 1 张。第一张会自动作为封面。</div>';
      return;
    }
    el.innerHTML = post.images.map(function (img, idx) {
      return (
        '<div class="image-item' + (idx === 0 ? ' cover-item' : '') + '" data-index="' + idx + '">' +
          '<div class="image-thumb"><img src="' + img.dataUrl + '" alt="配图 ' + (idx + 1) + '"></div>' +
          '<div class="image-meta">' +
            '<div class="image-name" title="' + escapeAttr(img.name) + '">' + escapeHtml(img.name) + '</div>' +
            '<div class="image-sub">' + img.width + '×' + img.height + ' · ' + formatBytes(img.size) + (img.converted ? ' · 已转 PNG' : '') + '</div>' +
            '<div class="image-actions">' +
              (idx === 0
                ? '<span class="badge cover">封面</span>'
                : '<button type="button" data-img-act="cover">设为封面</button>') +
              '<button type="button" data-img-act="left" title="前移" ' + (idx === 0 ? 'disabled' : '') + '>←</button>' +
              '<button type="button" data-img-act="right" title="后移" ' + (idx === post.images.length - 1 ? 'disabled' : '') + '>→</button>' +
              '<button type="button" data-img-act="remove">删除</button>' +
            '</div>' +
          '</div>' +
        '</div>'
      );
    }).join('');
  }

  function updateCardName() {
    const post = selectedPost();
    const el = document.getElementById('cardName');
    if (!post || !el) return;
    const name = post.authorName.trim();
    el.textContent = name || '未命名帖子';
    el.classList.toggle('card-name-placeholder', !name);
    const color = post.customNameColor && /^#[0-9a-fA-F]{6}$/.test(post.authorNameColor || '') ? post.authorNameColor : '';
    el.style.color = color || '';
    if (!post.avatar) {
      const avatarEl = document.getElementById('cardAvatar');
      if (avatarEl) avatarEl.innerHTML = '<span>' + escapeHtml(Array.from(name)[0] || '?') + '</span>';
    }
  }

  function updateCardMedia() {
    const post = selectedPost();
    if (!post) return;
    const avatarEl = document.getElementById('cardAvatar');
    if (avatarEl) {
      avatarEl.innerHTML = post.avatar
        ? '<img src="' + post.avatar.dataUrl + '" alt="头像">'
        : '<span>' + escapeHtml(Array.from(post.authorName.trim())[0] || '?') + '</span>';
    }
    const mediaEl = document.getElementById('cardMedia');
    if (!mediaEl) return;
    if (!post.images.length) {
      mediaEl.className = 'card-media is-empty';
      mediaEl.style.aspectRatio = '';
      mediaEl.innerHTML = '';
      return;
    }
    const cover = post.images[0];
    const ratio = cover.width / cover.height;
    mediaEl.className = 'card-media';
    mediaEl.style.aspectRatio = String(Number.isFinite(ratio) && ratio > 0 ? ratio : 1);
    mediaEl.innerHTML =
      '<img src="' + cover.dataUrl + '" alt="封面">' +
      (post.images.length > 1 ? '<div class="media-count">共 ' + post.images.length + ' 张</div>' : '');
  }

  function refreshPreview() {
    const post = selectedPost();
    if (!post) return;
    const raw = post.content || '';
    const analysis = analyzeLiteralCodes(raw);
    const html = renderRichHtml(analysis.text);
    const previewEl = document.getElementById('previewContent');
    if (previewEl) previewEl.innerHTML = html;
    const cardContent = document.getElementById('cardContent');
    if (cardContent) cardContent.innerHTML = html;
    const notice = document.getElementById('literalNotice');
    if (notice) {
      notice.textContent = analysis.count
        ? ('已自动保护 ' + analysis.count + ' 处非官方 :代码: 字面文本（导出时写入零宽空格）')
        : '';
    }
    const countEl = document.getElementById('charCount');
    if (countEl) countEl.textContent = Array.from(raw).length + ' 字符';
    updateCardName();
  }

  function renderEditor() {
    const panel = document.getElementById('editorPanel');
    if (!panel) return;
    const post = selectedPost();
    if (!post) {
      panel.innerHTML =
        '<div class="empty-state"><strong>还没有帖子</strong>点击左侧“新增帖子”开始配置，或导入已有 rhodes-posts.json。</div>';
      return;
    }
    const index = state.posts.indexOf(post);
    const mode = postMode(post);
    const badge = modeBadge(post);
    const colorValue = /^#[0-9a-fA-F]{6}$/.test(post.authorNameColor || '') ? post.authorNameColor : '#4a4a4a';
    const swatches = COLOR_PRESETS.map(function (color) {
      return '<button type="button" class="swatch" data-color="' + color + '" style="--c:' + color + '" title="文字颜色 ' + color + '"></button>';
    }).join('');
    const emojiItems = EMOJIS.map(function (item) {
      return '<button type="button" class="emoji-item" data-code="' + item.code + '" title=":' + item.code + ': ' +
        escapeAttr((item.unicode || []).join(' ')) + '"><span class="emoji-unicode">' +
        escapeHtml((item.unicode || []).join(' ') || '·') + '</span><span>:' + item.code + ':</span></button>';
    }).join('');

    panel.innerHTML =
      '<div class="editor-header">' +
        '<div>' +
          '<h2>编辑帖子 ' + (index + 1) + ' ' +
            '<span id="editorTypeBadge" class="badge ' + badge.cls + '">' + escapeHtml(badge.text) + '</span>' +
          '</h2>' +
          '<div class="editor-sub">内部 ID：' + escapeHtml(post.id) + '</div>' +
        '</div>' +
        '<div class="editor-header-actions">' +
          '<button type="button" id="btnDuplicatePost">复制为新帖</button>' +
          '<button type="button" id="btnDeletePost" class="danger">删除</button>' +
        '</div>' +
      '</div>' +

      '<div class="form-grid">' +
        '<div class="field">' +
          '<label for="authorNameInput">发帖人昵称 *</label>' +
          '<input type="text" id="authorNameInput" maxlength="64" placeholder="例如：ExampleUser" value="' + escapeAttr(post.authorName) + '">' +
        '</div>' +
        '<div class="field">' +
          '<label for="modeInput">操作方式 *</label>' +
          '<select id="modeInput">' +
            '<option value="insert"' + (mode === 'insert' ? ' selected' : '') + '>在此索引插入（新增帖）</option>' +
            '<option value="replace"' + (mode === 'replace' ? ' selected' : '') + '>替换此索引的官方帖</option>' +
            '<option value="replaceById"' + (mode === 'replaceById' ? ' selected' : '') + '>按官方帖子 ID 替换（高级）</option>' +
          '</select>' +
          '<div class="hint">插入 = 新增帖；替换 = 保留官方原 ID 与互动状态。</div>' +
        '</div>' +
        '<div class="field" id="indexField"' + (mode === 'replaceById' ? ' hidden' : '') + '>' +
          '<label for="indexInput">官方列表索引 *</label>' +
          '<input type="number" id="indexInput" min="0" step="1" value="' + escapeAttr(post.index == null ? '0' : String(post.index)) + '">' +
          '<div class="hint" id="indexHint"></div>' +
        '</div>' +
        '<div class="field" id="replaceIdField"' + (mode === 'replaceById' ? '' : ' hidden') + '>' +
          '<label for="replacePostIdInput">官方帖子 ID *</label>' +
          '<input type="text" id="replacePostIdInput" placeholder="填写官方帖子 ID" value="' + escapeAttr(post.replacePostId) + '">' +
          '<div class="hint">按 ID 替换，适用于任意列表/分页；忽略索引。</div>' +
        '</div>' +
        '<div class="field">' +
          '<label for="timeInput">发帖时间 <span class="hint" id="timeHint"></span></label>' +
          '<input type="datetime-local" id="timeInput" value="' + escapeAttr(post.timeLocal) + '"' + (mode !== 'insert' ? ' disabled' : '') + '>' +
        '</div>' +
        '<div class="field">' +
          '<label>昵称颜色</label>' +
          '<div class="color-row">' +
            '<label class="inline-check"><input type="checkbox" id="customColorToggle"' + (post.customNameColor ? ' checked' : '') + '> 自定义</label>' +
            '<input type="color" id="authorColorInput" value="' + colorValue + '"' + (post.customNameColor ? '' : ' disabled') + '>' +
            '<span class="hint" id="authorColorValue">' + (post.customNameColor ? colorValue : '页面默认') + '</span>' +
          '</div>' +
        '</div>' +
      '</div>' +

      '<div class="author-row">' +
        '<div class="avatar-preview" id="avatarPreview"></div>' +
        '<div class="avatar-controls">' +
          '<div class="avatar-buttons">' +
            '<button type="button" id="btnPickAvatar">选择头像</button>' +
            '<button type="button" id="btnRemoveAvatar" class="danger">移除</button>' +
          '</div>' +
          '<div class="avatar-info" id="avatarInfo"></div>' +
          '<input type="file" id="avatarInput" accept="image/*" hidden>' +
        '</div>' +
      '</div>' +

      '<section class="content-section">' +
        '<h3 class="section-title">文案 <span class="hint">支持 [c=#0098dc]颜色[/c]、**加粗**、~~删除线~~、[center]整行居中[/center]、:GsO3: 表情；不支持 HTML</span></h3>' +
        '<div class="content-editor">' +
          '<div class="editor-toolbar" id="editorToolbar">' +
            '<div class="toolbar-group">' +
              '<button type="button" id="btnBold" title="加粗 **文字** (Ctrl+B)"><b>B</b></button>' +
              '<button type="button" id="btnStrike" title="删除线 ~~文字~~"><s>S</s></button>' +
              '<button type="button" id="btnCenter" title="整行居中 [center]文字[/center]">居中</button>' +
            '</div>' +
            '<div class="toolbar-group" title="文字颜色">' +
              swatches +
              '<input type="color" id="colorInput" value="#0098dc" title="自定义文字颜色">' +
            '</div>' +
            '<div class="toolbar-group">' +
              '<div class="emoji-anchor">' +
                '<button type="button" id="btnEmoji" title="插入官方表情">表情 ▾</button>' +
                '<div id="emojiPicker" class="emoji-picker hidden">' + emojiItems + '</div>' +
              '</div>' +
              '<button type="button" id="btnConvertEmoji" title="将已映射的 Unicode Emoji 转换为官方 :code:">转换 Emoji</button>' +
              '<label class="toggle"><input type="checkbox" id="autoEmoji"' + (state.autoEmoji ? ' checked' : '') + '> 自动转换</label>' +
              '<button type="button" id="btnClearFormat" title="清除选中区域的格式标记">清除格式</button>' +
            '</div>' +
          '</div>' +
          '<textarea id="contentInput" placeholder="输入文案…&#10;例如：[c=#0098dc]官方蓝文字[/c] **加粗** ~~删除线~~&#10;[center]整行居中[/center] 👍">' + escapeHtml(post.content) + '</textarea>' +
        '</div>' +
        '<div class="editor-info">' +
          '<span id="literalNotice" class="literal-notice"></span>' +
          '<span id="charCount"></span>' +
        '</div>' +
        '<div class="preview-grid">' +
          '<div class="preview-pane">' +
            '<div class="pane-label">富文本渲染预览（与游戏解析器一致）</div>' +
            '<div id="previewContent" class="rich-preview"></div>' +
          '</div>' +
          '<div class="preview-pane card-pane">' +
            '<div class="pane-label">帖子卡片预览</div>' +
            '<div class="phone-card">' +
              '<div class="card-head">' +
                '<div class="card-avatar" id="cardAvatar"></div>' +
                '<span class="card-name" id="cardName"></span>' +
              '</div>' +
              '<div class="card-content rich-preview" id="cardContent"></div>' +
              '<div class="card-media is-empty" id="cardMedia"></div>' +
            '</div>' +
          '</div>' +
        '</div>' +
      '</section>' +

      '<section class="images-section">' +
        '<h3 class="section-title">配图 <span class="hint">第一张为封面 · 至少 1 张 · 支持任意尺寸与常见格式</span></h3>' +
        '<div id="imageDrop" class="dropzone">' +
          '<div class="dropzone-actions">' +
            '<span>拖放图片到此处，或</span>' +
            '<button type="button" id="btnPickImages">选择图片</button>' +
            '<span id="imageStatus" class="hint"></span>' +
          '</div>' +
          '<div class="hint">PNG / JPEG / WebP / GIF 保留原格式与动图；BMP / AVIF / SVG 等自动转为 PNG。第一张图片自动作为封面。</div>' +
          '<input type="file" id="imageInput" accept="image/*" multiple hidden>' +
        '</div>' +
        '<div id="imageList" class="image-list"></div>' +
      '</section>' +

      '<div id="validationBox" class="validation-box"></div>';

    emojiPickerOpen = false;
    bindEditorEvents(post);
    renderAvatarPreview();
    renderImageList();
    updateCardMedia();
    refreshPreview();
    renderValidation();
  }

  // ---------- editor event wiring ----------
  function bindEditorEvents(post) {
    const authorNameInput = document.getElementById('authorNameInput');
    const modeInput = document.getElementById('modeInput');
    const indexInput = document.getElementById('indexInput');
    const indexField = document.getElementById('indexField');
    const indexHint = document.getElementById('indexHint');
    const timeInput = document.getElementById('timeInput');
    const timeHint = document.getElementById('timeHint');
    const replaceInput = document.getElementById('replacePostIdInput');
    const replaceIdField = document.getElementById('replaceIdField');
    const typeBadge = document.getElementById('editorTypeBadge');

    function updateModeUI() {
      const mode = postMode(post);
      if (indexField) indexField.hidden = mode === 'replaceById';
      if (replaceIdField) replaceIdField.hidden = mode !== 'replaceById';
      if (indexInput) indexInput.disabled = mode === 'replaceById';
      if (replaceInput) replaceInput.disabled = mode !== 'replaceById';
      if (timeInput) timeInput.disabled = mode !== 'insert';
      if (indexHint) {
        indexHint.textContent = mode === 'replace'
          ? '0 = 官方第 1 条；按官方原始列表计数，超出则忽略。'
          : '0 = 官方第 1 条之前；按官方原始列表计数，超出则追加到末尾。';
      }
      if (timeHint) {
        timeHint.textContent = mode === 'insert'
          ? '同索引多条按时间倒序；不同索引按索引排序'
          : '替换保留官方原位置，时间不参与排序';
      }
      if (typeBadge) {
        const badge = modeBadge(post);
        typeBadge.textContent = badge.text;
        typeBadge.className = 'badge ' + badge.cls;
      }
    }
    updateModeUI();

    authorNameInput.addEventListener('input', function () {
      post.authorName = authorNameInput.value;
      updateCardName();
      updateSidebarItem(post);
      renderOrderPreview();
      renderValidation();
    });

    modeInput.addEventListener('change', function () {
      post.mode = modeInput.value;
      if (post.mode !== 'replaceById' && postIndex(post) === null) post.index = 0;
      updateModeUI();
      updateSidebarItem(post);
      renderOrderPreview();
      renderValidation();
    });

    indexInput.addEventListener('input', function () {
      const raw = indexInput.value.trim();
      post.index = /^\d+$/.test(raw) ? Number(raw) : null;
      updateSidebarItem(post);
      renderOrderPreview();
      renderValidation();
    });

    replaceInput.addEventListener('input', function () {
      post.replacePostId = replaceInput.value.trim();
      updateSidebarItem(post);
      renderOrderPreview();
      renderValidation();
    });

    timeInput.addEventListener('input', function () {
      const parsed = Date.parse(timeInput.value);
      post.timestamp = Number.isFinite(parsed) ? parsed : NaN;
      post.timeLocal = timeInput.value;
      updateSidebarItem(post);
      renderOrderPreview();
      renderValidation();
    });

    const customColorToggle = document.getElementById('customColorToggle');
    const authorColorInput = document.getElementById('authorColorInput');
    const authorColorValue = document.getElementById('authorColorValue');
    function syncAuthorColor() {
      post.customNameColor = customColorToggle.checked;
      post.authorNameColor = post.customNameColor ? authorColorInput.value : null;
      authorColorInput.disabled = !post.customNameColor;
      authorColorValue.textContent = post.customNameColor ? authorColorInput.value : '页面默认';
      updateCardName();
    }
    customColorToggle.addEventListener('change', syncAuthorColor);
    authorColorInput.addEventListener('input', function () {
      if (!customColorToggle.checked) return;
      post.authorNameColor = authorColorInput.value;
      authorColorValue.textContent = authorColorInput.value;
      updateCardName();
    });

    const avatarInput = document.getElementById('avatarInput');
    document.getElementById('btnPickAvatar').addEventListener('click', function () {
      avatarInput.click();
    });
    avatarInput.addEventListener('change', function () {
      const files = Array.from(avatarInput.files || []);
      avatarInput.value = '';
      if (files.length) handleAssetFiles([files[0]], 'avatar', post);
    });
    document.getElementById('btnRemoveAvatar').addEventListener('click', function () {
      post.avatar = null;
      renderAvatarPreview();
      updateCardMedia();
      updateSidebarItem(post);
      renderValidation();
    });

    document.getElementById('btnDuplicatePost').addEventListener('click', function () {
      duplicatePost(post.key);
    });
    document.getElementById('btnDeletePost').addEventListener('click', function () {
      deletePost(post.key);
    });

    const ta = document.getElementById('contentInput');
    ta.addEventListener('input', function () {
      if (state.autoEmoji && !isComposing) autoConvertTextarea(ta);
      post.content = ta.value;
      refreshPreview();
    });
    ta.addEventListener('compositionstart', function () { isComposing = true; });
    ta.addEventListener('compositionend', function () {
      isComposing = false;
      if (state.autoEmoji) autoConvertTextarea(ta);
      post.content = ta.value;
      refreshPreview();
    });
    ta.addEventListener('keydown', function (ev) {
      if ((ev.ctrlKey || ev.metaKey) && !ev.altKey && ev.key.toLowerCase() === 'b') {
        ev.preventDefault();
        applyInlineStyle({ kind: 'bold' });
      }
    });

    document.getElementById('btnBold').addEventListener('click', function () {
      applyInlineStyle({ kind: 'bold' });
    });
    document.getElementById('btnStrike').addEventListener('click', function () {
      applyInlineStyle({ kind: 'strike' });
    });
    document.getElementById('btnCenter').addEventListener('click', toggleCenter);
    document.getElementById('btnClearFormat').addEventListener('click', clearFormatting);
    Array.prototype.forEach.call(document.querySelectorAll('#editorToolbar .swatch'), function (btn) {
      btn.addEventListener('click', function () {
        applyInlineStyle({ kind: 'color', color: btn.dataset.color });
      });
    });
    document.getElementById('colorInput').addEventListener('change', function (ev) {
      applyInlineStyle({ kind: 'color', color: ev.target.value });
    });
    document.getElementById('btnConvertEmoji').addEventListener('click', convertEmojiInEditor);
    document.getElementById('autoEmoji').addEventListener('change', function (ev) {
      state.autoEmoji = ev.target.checked;
      if (state.autoEmoji && ta.value) {
        const res = convertUnicodeEmoji(ta.value);
        if (res.count > 0) {
          setTextareaValueAndSelection(ta, res.text, res.text.length, res.text.length);
          showToast('已转换 ' + res.count + ' 个 Emoji 为官方表情', 'ok');
        }
      }
    });

    const btnEmoji = document.getElementById('btnEmoji');
    const emojiPicker = document.getElementById('emojiPicker');
    btnEmoji.addEventListener('click', function (ev) {
      ev.stopPropagation();
      emojiPickerOpen = !emojiPickerOpen;
      emojiPicker.classList.toggle('hidden', !emojiPickerOpen);
    });
    emojiPicker.addEventListener('click', function (ev) {
      const item = ev.target.closest ? ev.target.closest('.emoji-item') : null;
      if (!item) return;
      insertEmojiCode(item.dataset.code);
    });

    const imageInput = document.getElementById('imageInput');
    const drop = document.getElementById('imageDrop');
    document.getElementById('btnPickImages').addEventListener('click', function () {
      imageInput.click();
    });
    imageInput.addEventListener('change', function () {
      const files = Array.from(imageInput.files || []);
      imageInput.value = '';
      if (files.length) handleAssetFiles(files, 'images', post);
    });
    drop.addEventListener('dragover', function (ev) {
      ev.preventDefault();
      drop.classList.add('dragover');
    });
    drop.addEventListener('dragleave', function () {
      drop.classList.remove('dragover');
    });
    drop.addEventListener('drop', function (ev) {
      ev.preventDefault();
      drop.classList.remove('dragover');
      const files = Array.from((ev.dataTransfer && ev.dataTransfer.files) || []);
      if (files.length) handleAssetFiles(files, 'images', post);
    });
    document.getElementById('imageList').addEventListener('click', function (ev) {
      const btn = ev.target.closest ? ev.target.closest('[data-img-act]') : null;
      const item = ev.target.closest ? ev.target.closest('.image-item') : null;
      if (!btn || !item) return;
      moveOrRemoveImage(post, Number(item.dataset.index), btn.dataset.imgAct);
    });
  }

  // ---------- image list actions ----------
  function moveOrRemoveImage(post, index, action) {
    const images = post.images;
    if (!images.length || index < 0 || index >= images.length) return;
    if (action === 'remove') {
      images.splice(index, 1);
    } else if (action === 'left' && index > 0) {
      const moved = images.splice(index, 1)[0];
      images.splice(index - 1, 0, moved);
    } else if (action === 'right' && index < images.length - 1) {
      const moved = images.splice(index, 1)[0];
      images.splice(index + 1, 0, moved);
    } else if (action === 'cover' && index > 0) {
      const moved = images.splice(index, 1)[0];
      images.unshift(moved);
    } else {
      return;
    }
    if (post.key === state.selectedKey) {
      renderImageList();
      updateCardMedia();
    }
    renderPostList();
    renderOrderPreview();
    renderValidation();
  }

  async function handleAssetFiles(files, kind, post) {
    if (!post || !files || !files.length) return;
    const pickBtn = document.getElementById('btnPickImages');
    if (pickBtn) pickBtn.disabled = true;
    let ok = 0;
    const errors = [];
    for (let i = 0; i < files.length; i += 1) {
      if (post.key === state.selectedKey) {
        const status = document.getElementById('imageStatus');
        if (status) status.textContent = '处理中 ' + (i + 1) + '/' + files.length + '…';
      }
      try {
        const asset = await buildAssetFromFile(files[i]);
        if (kind === 'avatar') post.avatar = asset;
        else post.images.push(asset);
        ok += 1;
        if (post.key === state.selectedKey) {
          if (kind === 'avatar') renderAvatarPreview();
          else renderImageList();
          updateCardMedia();
        }
        if (kind === 'images') renderPostList();
        else updateSidebarItem(post);
      } catch (e) {
        errors.push((files[i].name || '图片') + '：' + (e.message || '处理失败'));
      }
    }
    if (pickBtn) pickBtn.disabled = false;
    if (post.key === state.selectedKey) {
      const status = document.getElementById('imageStatus');
      if (status) status.textContent = '';
    }
    renderOrderPreview();
    renderValidation();
    if (errors.length) {
      showToast(errors[0] + (errors.length > 1 ? '（共 ' + errors.length + ' 项失败）' : ''), 'error');
    } else if (ok > 0) {
      showToast(kind === 'avatar' ? '头像已更新' : '已添加 ' + ok + ' 张图片', 'ok');
    }
  }

  // ---------- rich text editing helpers ----------
  function getLineSpans(text) {
    const spans = [];
    let start = 0;
    while (true) {
      const idx = text.indexOf('\n', start);
      if (idx === -1) {
        spans.push({ start: start, end: text.length, text: text.slice(start) });
        break;
      }
      spans.push({ start: start, end: idx, text: text.slice(start, idx) });
      start = idx + 1;
    }
    return spans;
  }
  function findDelimSpans(line, delim) {
    const spans = [];
    let i = 0;
    while (i < line.length) {
      const a = line.indexOf(delim, i);
      if (a < 0) break;
      const b = line.indexOf(delim, a + delim.length);
      if (b < 0) break;
      spans.push({ start: a, end: b + delim.length });
      i = b + delim.length;
    }
    return spans;
  }
  function findColorSpans(line) {
    const re = /\[c=(#[0-9a-fA-F]{3,6})\]([\s\S]*?)\[\/c\]/g;
    const spans = [];
    let m;
    while ((m = re.exec(line)) !== null) {
      const openLen = 3 + m[1].length + 1;
      const closeStart = m.index + openLen + m[2].length;
      spans.push({
        start: m.index,
        end: closeStart + 4,
        colorStart: m.index,
        colorEnd: m.index + openLen,
        contentStart: m.index + openLen,
        contentEnd: closeStart,
        color: m[1]
      });
      if (m[0].length === 0) re.lastIndex += 1;
    }
    return spans;
  }
  function mapPosUnwrap(pos, openStart, openLen, closeStart, closeLen) {
    let result = pos;
    if (result > openStart) result -= openLen;
    if (result > closeStart - openLen) result -= closeLen;
    return result;
  }
  function setTextareaValueAndSelection(ta, value, start, end) {
    ta.value = value;
    ta.focus();
    const len = value.length;
    const s = Math.max(0, Math.min(len, start == null ? len : start));
    const e = Math.max(s, Math.min(len, end == null ? s : end));
    ta.setSelectionRange(s, e);
    const post = selectedPost();
    if (post) post.content = value;
    refreshPreview();
  }
  function autoConvertTextarea(ta) {
    const old = ta.value;
    if (!old) return 0;
    const res = convertUnicodeEmoji(old);
    if (!res.count) return 0;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    const prefix = convertUnicodeEmoji(old.slice(0, s)).text;
    const suffix = convertUnicodeEmoji(old.slice(e)).text;
    ta.value = res.text;
    const newS = prefix.length;
    const newE = Math.max(newS, res.text.length - suffix.length);
    ta.setSelectionRange(newS, newE);
    return res.count;
  }
  function wrapPartIfNeeded(part, style) {
    if (style.kind === 'bold' || style.kind === 'strike') {
      const delim = style.kind === 'bold' ? '**' : '~~';
      if (part.indexOf(delim) !== -1) {
        return part.split(delim).join('');
      }
      return delim + part + delim;
    }
    if (style.kind === 'color') {
      const m = part.match(/^\[c=(#[0-9a-fA-F]{3,6})\]([\s\S]*)\[\/c\]$/);
      if (m) {
        if (m[1].toLowerCase() === style.color.toLowerCase()) return m[2];
        return '[c=' + style.color + ']' + m[2] + '[/c]';
      }
      return '[c=' + style.color + ']' + part + '[/c]';
    }
    return part;
  }
  function insertPlaceholder(style) {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const placeholder = '文字';
    let open = '';
    let close = '';
    if (style.kind === 'bold') { open = '**'; close = '**'; }
    else if (style.kind === 'strike') { open = '~~'; close = '~~'; }
    else if (style.kind === 'color') { open = '[c=' + style.color + ']'; close = '[/c]'; }
    else return;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    const text = ta.value;
    const replacement = open + placeholder + close;
    setTextareaValueAndSelection(ta, text.slice(0, s) + replacement + text.slice(e), s + open.length, s + open.length + placeholder.length);
  }
  function applyInlineStyle(style) {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const text = ta.value;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    if (s === e) {
      insertPlaceholder(style);
      return;
    }
    const selected = text.slice(s, e);
    if (selected.indexOf('\n') !== -1) {
      const replacement = selected.split('\n').map(function (part) {
        return part ? wrapPartIfNeeded(part, style) : part;
      }).join('\n');
      setTextareaValueAndSelection(ta, text.slice(0, s) + replacement + text.slice(e), s, s + replacement.length);
      return;
    }
    const lineStart = text.lastIndexOf('\n', s - 1) + 1;
    let lineEnd = text.indexOf('\n', e);
    if (lineEnd < 0) lineEnd = text.length;
    const line = text.slice(lineStart, lineEnd);
    const ls = s - lineStart;
    const le = e - lineStart;
    let newLine = line;
    let newLs = ls;
    let newLe = le;
    if (style.kind === 'bold' || style.kind === 'strike') {
      const delim = style.kind === 'bold' ? '**' : '~~';
      const enclosing = findDelimSpans(line, delim)
        .filter(function (sp) { return sp.start <= ls && le <= sp.end; })
        .sort(function (a, b) { return (a.end - a.start) - (b.end - b.start); })[0];
      if (enclosing) {
        newLine = line.slice(0, enclosing.start) + line.slice(enclosing.start + delim.length, enclosing.end - delim.length) + line.slice(enclosing.end);
        const closeStart = enclosing.end - delim.length;
        newLs = mapPosUnwrap(ls, enclosing.start, delim.length, closeStart, delim.length);
        newLe = mapPosUnwrap(le, enclosing.start, delim.length, closeStart, delim.length);
      } else if (line.slice(ls, le).indexOf(delim) !== -1) {
        const cleaned = line.slice(ls, le).split(delim).join('');
        newLine = line.slice(0, ls) + cleaned + line.slice(le);
        newLs = ls;
        newLe = ls + cleaned.length;
      } else {
        newLine = line.slice(0, ls) + delim + line.slice(ls, le) + delim + line.slice(le);
        newLs = ls + delim.length;
        newLe = le + delim.length;
      }
    } else if (style.kind === 'color') {
      const enclosing = findColorSpans(line)
        .filter(function (sp) { return sp.start <= ls && le <= sp.end; })
        .sort(function (a, b) { return (a.end - a.start) - (b.end - b.start); })[0];
      if (enclosing) {
        const openLen = enclosing.colorEnd - enclosing.colorStart;
        const closeLen = enclosing.end - enclosing.contentEnd;
        if (enclosing.color.toLowerCase() === style.color.toLowerCase()) {
          newLine = line.slice(0, enclosing.colorStart) + line.slice(enclosing.contentStart, enclosing.contentEnd) + line.slice(enclosing.end);
          newLs = mapPosUnwrap(ls, enclosing.colorStart, openLen, enclosing.contentEnd, closeLen);
          newLe = mapPosUnwrap(le, enclosing.colorStart, openLen, enclosing.contentEnd, closeLen);
        } else {
          const newOpen = '[c=' + style.color + ']';
          newLine = line.slice(0, enclosing.colorStart) + newOpen + line.slice(enclosing.colorEnd);
          const delta = newOpen.length - openLen;
          newLs = ls + delta;
          newLe = le + delta;
        }
      } else {
        const open = '[c=' + style.color + ']';
        newLine = line.slice(0, ls) + open + line.slice(ls, le) + '[/c]' + line.slice(le);
        newLs = ls + open.length;
        newLe = le + open.length;
      }
    }
    const newText = text.slice(0, lineStart) + newLine + text.slice(lineEnd);
    setTextareaValueAndSelection(ta, newText, lineStart + newLs, lineStart + newLe);
  }
  function toggleCenter() {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const text = ta.value;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    const spans = getLineSpans(text);
    const affected = [];
    spans.forEach(function (sp, idx) {
      if (s === e) {
        if (s >= sp.start && s <= sp.end) affected.push(idx);
      } else if (sp.end > s && sp.start < e) {
        affected.push(idx);
      }
    });
    if (!affected.length) return;
    const affectedSet = new Set(affected);
    const firstAffected = affected[0];
    const lastAffected = affected[affected.length - 1];
    const lines = text.split('\n');
    let out = '';
    let firstStart = null;
    let lastEnd = null;
    let cursorPos = null;
    for (let idx = 0; idx < lines.length; idx += 1) {
      const line = lines[idx];
      let newLine = line;
      if (affectedSet.has(idx)) {
        const m = line.match(RE_CENTER_GLOBAL);
        if (m) newLine = m[1];
        else if (line.trim() !== '') newLine = '[center]' + line + '[/center]';
      }
      if (idx === firstAffected) firstStart = out.length;
      if (idx === lastAffected) lastEnd = out.length + newLine.length;
      if (s === e && idx === firstAffected) {
        const oldStart = spans[idx].start;
        const rel = s - oldStart;
        if (newLine !== line) {
          if (newLine.indexOf('[center]' + line + '[/center]') === 0) {
            cursorPos = out.length + Math.min(newLine.length, rel + 8);
          } else if (line.indexOf('[center]') === 0) {
            cursorPos = out.length + Math.max(0, rel - 8);
          } else {
            cursorPos = out.length + Math.min(newLine.length, rel);
          }
        } else {
          cursorPos = out.length + Math.min(newLine.length, rel);
        }
      }
      out += newLine;
      if (idx < lines.length - 1) out += '\n';
    }
    const newS = s !== e ? firstStart : cursorPos;
    const newE = s !== e ? lastEnd : cursorPos;
    setTextareaValueAndSelection(ta, out, newS, newE);
  }
  function stripMarkup(value) {
    return String(value)
      .replace(/\[center\]|\[\/center\]/g, '')
      .replace(/\[c=#[0-9a-fA-F]{3,6}\]/g, '')
      .replace(/\[\/c\]/g, '')
      .replace(/\*\*/g, '')
      .replace(/~~/g, '');
  }
  function clearFormatting() {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const text = ta.value;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    if (s === e) {
      const lineStart = text.lastIndexOf('\n', s - 1) + 1;
      let lineEnd = text.indexOf('\n', s);
      if (lineEnd < 0) lineEnd = text.length;
      const cleaned = stripMarkup(text.slice(lineStart, lineEnd));
      setTextareaValueAndSelection(ta, text.slice(0, lineStart) + cleaned + text.slice(lineEnd), lineStart, lineStart + cleaned.length);
    } else {
      const cleaned = stripMarkup(text.slice(s, e));
      setTextareaValueAndSelection(ta, text.slice(0, s) + cleaned + text.slice(e), s, s + cleaned.length);
    }
  }
  function insertEmojiCode(code) {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    const token = ':' + code + ':';
    const text = ta.value;
    setTextareaValueAndSelection(ta, text.slice(0, s) + token + text.slice(e), s + token.length, s + token.length);
    closeEmojiPicker();
  }
  function closeEmojiPicker() {
    emojiPickerOpen = false;
    const picker = document.getElementById('emojiPicker');
    if (picker) picker.classList.add('hidden');
  }
  function convertEmojiInEditor() {
    const ta = document.getElementById('contentInput');
    if (!ta) return;
    const text = ta.value;
    const s = ta.selectionStart;
    const e = ta.selectionEnd;
    const source = s !== e ? text.slice(s, e) : text;
    const res = convertUnicodeEmoji(source);
    if (!res.count) {
      showToast('没有可转换的 Unicode Emoji（未映射的字符会保留原样）');
      return;
    }
    if (s !== e) {
      setTextareaValueAndSelection(ta, text.slice(0, s) + res.text + text.slice(e), s, s + res.text.length);
    } else {
      const prefix = convertUnicodeEmoji(text.slice(0, s)).text;
      setTextareaValueAndSelection(ta, res.text, prefix.length, prefix.length);
    }
    showToast('已转换 ' + res.count + ' 个 Emoji 为官方表情', 'ok');
  }

  // ---------- post management ----------
  function selectPost(key) {
    if (state.selectedKey === key || !state.posts.some(function (p) { return p.key === key; })) return;
    state.selectedKey = key;
    renderPostList();
    renderEditor();
  }
  function addPost(focus) {
    const post = createEmptyPost();
    state.posts.push(post);
    state.selectedKey = post.key;
    renderAll();
    if (focus !== false) {
      const input = document.getElementById('authorNameInput');
      if (input) {
        input.focus();
        if (input.scrollIntoView) input.scrollIntoView({ block: 'center', behavior: 'smooth' });
      }
    }
  }
  function duplicatePost(key) {
    const idx = state.posts.findIndex(function (p) { return p.key === key; });
    if (idx < 0) return;
    const src = state.posts[idx];
    const clone = {
      key: uid(),
      id: randomId(21),
      timeLocal: src.timeLocal,
      timestamp: src.timestamp,
      mode: 'insert',
      index: postIndex(src) === null ? 0 : postIndex(src),
      replacePostId: '',
      authorName: src.authorName,
      customNameColor: src.customNameColor,
      authorNameColor: src.authorNameColor,
      avatar: src.avatar ? Object.assign({}, src.avatar, { key: uid() }) : null,
      content: src.content,
      images: src.images.map(function (img) { return Object.assign({}, img, { key: uid() }); })
    };
    state.posts.splice(idx + 1, 0, clone);
    state.selectedKey = clone.key;
    renderAll();
    showToast('已复制为新帖（新 ID，作为新增帖）');
  }
  function deletePost(key) {
    const idx = state.posts.findIndex(function (p) { return p.key === key; });
    if (idx < 0) return;
    state.posts.splice(idx, 1);
    if (state.selectedKey === key) {
      const next = state.posts[idx] || state.posts[idx - 1] || null;
      state.selectedKey = next ? next.key : null;
    }
    renderAll();
  }
  function movePost(key, delta) {
    const idx = state.posts.findIndex(function (p) { return p.key === key; });
    const target = idx + delta;
    if (idx < 0 || target < 0 || target >= state.posts.length) return;
    const moved = state.posts.splice(idx, 1)[0];
    state.posts.splice(target, 0, moved);
    renderPostList();
    renderOrderPreview();
    renderValidation();
  }
  function onPostListClick(ev) {
    const target = ev.target;
    const item = target && target.closest ? target.closest('.post-item') : null;
    if (!item) return;
    const key = item.dataset.key;
    const actionBtn = target.closest('[data-act]');
    if (actionBtn) {
      ev.stopPropagation();
      const action = actionBtn.dataset.act;
      if (action === 'up') movePost(key, -1);
      else if (action === 'down') movePost(key, 1);
      else if (action === 'dup') duplicatePost(key);
      else if (action === 'del') deletePost(key);
      return;
    }
    selectPost(key);
  }

  // ---------- import / export ----------
  function exportConfig() {
    const result = validateState();
    if (result.errors.length) {
      showToast('无法导出：请先修复 ' + result.errors.length + ' 个问题', 'error');
      const box = document.getElementById('validationBox');
      if (box && box.scrollIntoView) box.scrollIntoView({ behavior: 'smooth', block: 'center' });
      return;
    }
    const config = buildConfig();
    const json = JSON.stringify(config, null, 2);
    const blob = new Blob([json], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'rhodes-posts.json';
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(function () { URL.revokeObjectURL(url); }, 1500);
    showToast('已导出 rhodes-posts.json（' + state.posts.length + ' 条帖子，' + formatBytes(blob.size) + '）', 'ok');
  }
  async function copyJson() {
    const result = validateState();
    if (result.errors.length) {
      showToast('无法复制：请先修复 ' + result.errors.length + ' 个问题', 'error');
      return;
    }
    const json = JSON.stringify(buildConfig(), null, 2);
    let copied = false;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(json);
        copied = true;
      }
    } catch (e) {
      copied = false;
    }
    if (!copied) {
      try {
        const helper = document.createElement('textarea');
        helper.value = json;
        helper.style.position = 'fixed';
        helper.style.left = '-9999px';
        document.body.appendChild(helper);
        helper.select();
        copied = document.execCommand('copy');
        helper.remove();
      } catch (e) {
        copied = false;
      }
    }
    showToast(copied ? '已复制配置 JSON' : '复制失败，请使用“导出 rhodes-posts.json”按钮', copied ? 'ok' : 'error');
  }
  async function importConfigFile(file) {
    if (!file) return;
    try {
      const text = await file.text();
      const obj = JSON.parse(text);
      if (!obj || !Array.isArray(obj.posts)) throw new Error('不是有效的 rhodes-posts.json（缺少 posts 数组）');
      const placement = obj.placement && typeof obj.placement === 'object' ? obj.placement : {};
      const placementIndex = (Number.isInteger(placement.officialIndex) && placement.officialIndex >= 0)
        ? placement.officialIndex
        : 0;
      const posts = [];
      for (let i = 0; i < obj.posts.length; i += 1) {
        const item = obj.posts[i];
        if (!item || typeof item !== 'object') throw new Error('第 ' + (i + 1) + ' 条帖子格式错误');
        const author = item.author && typeof item.author === 'object' ? item.author : {};
        let ts = Number(item.timestamp);
        if (!Number.isFinite(ts) || ts <= 0) ts = item.time ? Date.parse(item.time) : NaN;
        if (!Number.isFinite(ts)) ts = Date.now();
        const rawReplaceId = typeof item.replacePostId === 'string' ? item.replacePostId.trim() : '';
        const mode = POST_MODES.indexOf(item.mode) !== -1
          ? item.mode
          : (rawReplaceId ? 'replaceById' : 'insert');
        const rawIndex = (Number.isInteger(item.index) && item.index >= 0) ? item.index : null;
        const index = mode === 'replaceById' ? 0 : (rawIndex === null ? placementIndex : rawIndex);
        const post = {
          key: uid(),
          id: (typeof item.id === 'string' && /^[A-Za-z0-9_-]{21}$/.test(item.id.trim())) ? item.id.trim() : randomId(21),
          timestamp: ts,
          timeLocal: toLocalInputValue(new Date(ts)),
          mode: mode,
          index: index,
          replacePostId: mode === 'replaceById' ? rawReplaceId : '',
          authorName: typeof author.name === 'string' ? author.name : '',
          customNameColor: !!(author.nameColor && /^#[0-9a-fA-F]{6}$/.test(author.nameColor)),
          authorNameColor: (author.nameColor && /^#[0-9a-fA-F]{6}$/.test(author.nameColor)) ? author.nameColor : null,
          avatar: null,
          content: typeof item.content === 'string' ? item.content : '',
          images: []
        };
        if (author.avatar && author.avatar.data) {
          try {
            post.avatar = await assetFromConfig(author.avatar, 'avatar');
          } catch (e) {
            throw new Error('第 ' + (i + 1) + ' 条帖子头像无效：' + (e.message || '格式错误'));
          }
        }
        if (Array.isArray(item.images)) {
          for (let j = 0; j < item.images.length; j += 1) {
            try {
              post.images.push(await assetFromConfig(item.images[j], 'image-' + (j + 1)));
            } catch (e) {
              throw new Error('第 ' + (i + 1) + ' 条帖子配图 ' + (j + 1) + ' 无效：' + (e.message || '格式错误'));
            }
          }
        }
        posts.push(post);
      }
      state.posts = posts;
      state.selectedKey = posts.length ? posts[0].key : null;
      renderAll();
      showToast('已导入 ' + posts.length + ' 条帖子', 'ok');
    } catch (e) {
      console.error(e);
      showToast('导入失败：' + (e.message || '文件格式错误'), 'error');
    }
  }

  // ---------- init ----------
  function init() {
    document.getElementById('btnAddPost').addEventListener('click', function () { addPost(true); });
    document.getElementById('btnExport').addEventListener('click', exportConfig);
    document.getElementById('btnCopy').addEventListener('click', copyJson);
    const importFile = document.getElementById('importFile');
    document.getElementById('btnImport').addEventListener('click', function () { importFile.click(); });
    importFile.addEventListener('change', function () {
      const file = importFile.files && importFile.files[0];
      importFile.value = '';
      if (file) importConfigFile(file);
    });
    document.getElementById('postList').addEventListener('click', onPostListClick);
    document.addEventListener('click', function (ev) {
      if (!emojiPickerOpen) return;
      const target = ev.target;
      if (target && target.closest && target.closest('.emoji-anchor')) return;
      closeEmojiPicker();
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape' && emojiPickerOpen) closeEmojiPicker();
    });

    state.posts = [createEmptyPost()];
    state.selectedKey = state.posts[0].key;
    renderAll();

    window.__postBuilder = {
      state: state,
      emojis: EMOJIS,
      selectedPost: selectedPost,
      createEmptyPost: createEmptyPost,
      buildConfig: buildConfig,
      validateState: validateState,
      parseRich: parseRich,
      renderRichHtml: renderRichHtml,
      analyzeLiteralCodes: analyzeLiteralCodes,
      convertUnicodeEmoji: convertUnicodeEmoji,
      normalizeMode: normalizeMode,
      insertGroups: insertGroups,
      importConfigFile: importConfigFile,
      exportConfig: exportConfig,
      renderAll: renderAll,
      addPost: addPost
    };
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
