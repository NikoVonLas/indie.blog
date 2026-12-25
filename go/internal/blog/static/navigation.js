// Only explicit UI strings use this dictionary; author content is never translated.
let uiMessages;
window.blogText = (text) => {
  if (document.documentElement.lang !== 'en') return text;
  uiMessages ??= JSON.parse(document.getElementById('ui-text')?.textContent || '{}');
  return uiMessages[text] || text;
};
// Keep navigation available without JavaScript; collapse it only after initialization.
(() => {
  document.documentElement.setAttribute('data-js', '');
  document.addEventListener('DOMContentLoaded', () => {
    const share = document.querySelector('.footer-share');
    if (share && typeof navigator.share === 'function') {
      const url = document.querySelector('link[rel="canonical"]')?.href || location.href;
      const data = { title: document.title, url };
      if (!navigator.canShare || navigator.canShare(data)) {
        share.hidden = false;
        share.addEventListener('click', async () => {
          try {
            await navigator.share(data);
          } catch (error) {
            if (error.name !== 'AbortError') console.warn('Sharing failed', error.name);
          }
        });
      }
    }

    const language = document.querySelector('.language-picker');
    language?.addEventListener('submit', () => {
      language.querySelector('[name="next"]').value = location.pathname + location.search + location.hash;
    });
    const button = document.querySelector('.header-burger');
    const menu = document.querySelector('#header-menu');
    button.addEventListener('click', () => {
      const open = menu.classList.toggle('header-menu-visible');
      button.setAttribute('aria-expanded', String(open));
      button.setAttribute('aria-label', open ? button.dataset.closeLabel : button.dataset.openLabel);
    });
  });
})();
