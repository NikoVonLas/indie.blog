(() => {
  const en = document.documentElement.lang === 'en';
  const clock = seconds => Number.isFinite(seconds)
    ? Math.floor(seconds / 60) + ':' + String(Math.floor(seconds % 60)).padStart(2, '0')
    : '–:––';

  for (const audio of document.querySelectorAll('.prose figure > audio[controls]')) {
    if (!audio.canPlayType('audio/mpeg') || audio.error) continue;
    const figure = audio.parentElement;
    const controls = document.createElement('div');
    controls.className = 'track-controls';
    controls.innerHTML = `<button type="button"><svg aria-hidden="true" viewBox="0 0 24 24"><path/></svg></button>
      <div class="track-info"><div class="track-title"></div><input type="range" min="0" step="1" disabled></div>
      <span class="track-time"></span>`;
    const title = controls.querySelector('.track-title');
    const caption = figure.querySelector('figcaption');
    title.textContent = caption?.textContent || 'MP3';
    const button = controls.querySelector('button');
    const seek = controls.querySelector('input');
    seek.setAttribute('aria-label', en ? 'Seek' : 'Перемотка');
    const time = controls.querySelector('.track-time');
    const updateTime = () => {
      seek.disabled = !Number.isFinite(audio.duration) || audio.duration <= 0;
      if (!seek.disabled) seek.max = Math.ceil(audio.duration);
      seek.value = Math.floor(audio.currentTime);
      seek.setAttribute('aria-valuetext', clock(audio.currentTime));
      time.textContent = clock(audio.currentTime) + ' / ' + clock(audio.duration);
    };
    const updateButton = () => {
      const play = en ? 'Play' : 'Воспроизвести';
      const pause = en ? 'Pause' : 'Пауза';
      button.setAttribute('aria-label', (audio.paused ? play : pause) + ' ' + title.textContent);
      button.querySelector('path').setAttribute('d', audio.paused ? 'M6 3L21 12L6 21Z' : 'M5 4H10V20H5ZM14 4H19V20H14Z');
    };
    const fallback = () => {
      controls.remove();
      audio.hidden = false;
      if (caption) caption.hidden = false;
    };
    button.addEventListener('click', () => {
      if (audio.paused) audio.play().catch(error => { if (error.name !== 'AbortError') fallback(); });
      else audio.pause();
    });
    seek.addEventListener('input', () => { audio.currentTime = Number(seek.value); });
    for (const event of ['timeupdate', 'durationchange', 'loadedmetadata']) audio.addEventListener(event, updateTime);
    for (const event of ['play', 'pause', 'ended']) audio.addEventListener(event, updateButton);
    audio.addEventListener('error', fallback);
    updateTime();
    updateButton();
    audio.after(controls);
    audio.hidden = true;
    if (caption) caption.hidden = true;
  }
})();
