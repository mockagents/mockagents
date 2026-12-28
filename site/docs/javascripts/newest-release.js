// The theme's repository box shows the release that GitHub labels "Latest", which
// is never a release candidate. Show the newest published release instead. If the
// request fails, the box keeps the theme's value.
(() => {
  const url = "https://api.github.com/repos/mockagents/mockagents/releases?per_page=10";
  const cacheKey = "mockagents-newest-release";
  let tag = null;

  const show = () => {
    if (!tag) return;
    for (const fact of document.querySelectorAll(".md-source__fact--version")) {
      if (fact.textContent !== tag) fact.textContent = tag;
    }
  };

  // The theme fills the box after the page loads, and again when it replaces the page.
  new MutationObserver(show).observe(document.body, { childList: true, subtree: true });

  tag = sessionStorage.getItem(cacheKey);
  if (tag) return show();

  fetch(url)
    .then((response) => (response.ok ? response.json() : []))
    .then((releases) => {
      const newest = releases
        .filter((release) => !release.draft)
        .sort((a, b) => Date.parse(b.published_at) - Date.parse(a.published_at))[0];
      if (!newest) return;
      tag = newest.tag_name;
      sessionStorage.setItem(cacheKey, tag);
      show();
    })
    .catch(() => {});
})();
