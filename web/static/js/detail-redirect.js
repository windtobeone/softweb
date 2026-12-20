(function () {
  const id = new URLSearchParams(window.location.search).get('id');
  const target = id ? ('/?id=' + encodeURIComponent(id)) : '/';
  try {
    window.location.replace(target);
  } catch (_) {}

  document.addEventListener('DOMContentLoaded', () => {
    if (id) {
      const a = document.getElementById('fallbackLink');
      if (a) a.href = target;
    }
  });
})();

