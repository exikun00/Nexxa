(function () {
  try {
    var raw = localStorage.getItem('nexxa_theme_cache');
    if (!raw) return;
    var parsed = JSON.parse(raw);
    var lightHex = {
      rose: '#FDE2E4',
      sakura: '#FAD2E1',
      mint: '#E2ECE9',
      sky: '#BEE1E6',
      periwinkle: '#DFE7FD',
    };
    var darkHex = {
      rose: '#161418',
      sakura: '#16141A',
      mint: '#141918',
      sky: '#14191D',
      periwinkle: '#151821',
    };
    var colors = ['rose', 'sakura', 'mint', 'sky', 'periwinkle'];
    var modes = ['light', 'dark'];
    var color = document.documentElement.dataset.theme || 'periwinkle';
    var mode = document.documentElement.dataset.mode || 'light';

    if (parsed && colors.indexOf(parsed.color) !== -1) {
      color = parsed.color;
      document.documentElement.dataset.theme = color;
    }
    if (parsed && modes.indexOf(parsed.mode) !== -1) {
      mode = parsed.mode;
      document.documentElement.dataset.mode = mode;
    }

    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.content = mode === 'dark' ? darkHex[color] : lightHex[color];
    }
  } catch (_) {}
})();
