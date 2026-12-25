(() => {
  const post = document.querySelector('.prose.post');
  if (!post?.querySelector('.footnote-ref')) return;

  const tip = document.createElement('div');
  tip.className = 'footnote-popup';
  tip.hidden = true;
  tip.setAttribute('role', 'tooltip');
  document.body.append(tip);
  let active;
  const close = () => {
    if (!active) return;
    active.setAttribute('aria-expanded', 'false');
    active = null;
    tip.hidden = true;
  };
  function show(button, text, pointer) {
    close();
    active = button;
    button.setAttribute('aria-expanded', 'true');
    tip.textContent = text;
    tip.hidden = false;
    const rect = button.getBoundingClientRect();
    const x = pointer ? pointer.clientX : rect.left + rect.width / 2;
    const below = (pointer ? pointer.clientY : rect.bottom) + 12;
    const above = (pointer ? pointer.clientY : rect.top) - tip.offsetHeight - 12;
    const left = Math.min(x - tip.offsetWidth / 2, innerWidth - tip.offsetWidth - 12);
    tip.style.left = Math.max(12, left) + 'px';
    tip.style.top = Math.max(12, below + tip.offsetHeight <= innerHeight - 12 ? below : above) + 'px';
  }

  for (const list of post.querySelectorAll('.footnotes')) {
    const scope = list.parentElement;
    const notes = [...list.querySelectorAll('ol > li[id]')];
    if (!notes.length) continue;
    // Leave rich or lengthy endnotes intact, including their links and numbering.
    const entries = notes.map(note => {
      const copy = note.cloneNode(true);
      copy.querySelectorAll('.footnote-backref').forEach(link => link.remove());
      const text = copy.textContent.trim();
      const refs = [...scope.querySelectorAll('sup > a.footnote-ref')].filter(ref =>
        ref.hash === '#' + note.id && ref.closest('.block-text, .block-media, .post') === scope);
      if (!refs.length || !text || text.length > 300 || copy.querySelector('a, img, pre, audio, video, ol, ul')) return null;
      return { refs, text };
    });
    if (entries.includes(null)) continue;
    for (const { refs, text } of entries) {
      for (const ref of refs) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'footnote-star';
        button.textContent = '*';
        const label = document.documentElement.lang === 'en' ? 'Footnote' : 'Сноска';
        button.setAttribute('aria-label', label + ' ' + ref.textContent);
        button.setAttribute('aria-description', text);
        button.setAttribute('aria-expanded', 'false');
        button.addEventListener('pointerenter', e => {
          if (e.pointerType === 'mouse') show(button, text, e);
        });
        button.addEventListener('pointerleave', e => {
          if (active === button && e.pointerType === 'mouse') close();
        });
        button.addEventListener('focus', () => {
          if (button.matches(':focus-visible') && active !== button) show(button, text);
        });
        button.addEventListener('blur', () => { if (active === button) close(); });
        button.addEventListener('click', e => {
          if (active !== button) show(button, text);
          else if (e.pointerType !== 'mouse') close();
        });
        ref.replaceWith(button);
      }
    }
    list.hidden = true;
  }
  document.addEventListener('pointerdown', e => {
    if (e.target !== active && e.target !== tip) close();
  });
  document.addEventListener('keydown', e => { if (e.key === 'Escape') close(); });
  window.addEventListener('scroll', close, true);
  window.addEventListener('resize', close);
})();
