#!/usr/bin/env node
/*
 * harvest_clearance.js <url> [out.json]
 *
 * Opens the URL in the image's Chromium, waits for the Cloudflare JS challenge to
 * clear, and writes the cookie jar in the shape cfprobe.py replay reads.
 *
 * The point is not to bypass the challenge — the browser solves it legitimately once
 * and hands over `cf_clearance`. The cookie is bound to the IP that earned it, so run
 * this from the same egress you will replay from (pass --proxy or set HTTPS_PROXY).
 *
 *   CHROMIUM=/usr/local/bin/chromium node harvest_clearance.js https://target.tld cookies.json
 *   python3 cfprobe.py replay --url https://target.tld/api/x --cookies cookies.json
 *
 * Options after the two positionals are read from the environment:
 *   CHROMIUM       chromium/chrome binary (default: /usr/local/bin/chromium)
 *   HTTPS_PROXY    passed to the browser when set
 *   CF_TIMEOUT_MS  how long to wait for the challenge to clear (default 45000)
 *   CF_HEADFUL     "1" to watch it happen (needs a display)
 */
const fs = require('fs');
const path = require('path');

let puppeteer;
try {
  puppeteer = require('puppeteer-core');
} catch {
  console.error('[!] puppeteer-core not resolvable (NODE_PATH=/usr/local/lib/node_modules)');
  process.exit(1);
}

const url = process.argv[2];
const out = process.argv[3] || 'cookies.json';
if (!url) {
  console.error('usage: harvest_clearance.js <url> [out.json]');
  process.exit(2);
}

const CHROMIUM = process.env.CHROMIUM || '/usr/local/bin/chromium';
const TIMEOUT = parseInt(process.env.CF_TIMEOUT_MS || '45000', 10);
const PROXY = process.env.HTTPS_PROXY || process.env.https_proxy || '';

// A cleared page no longer contains these. Checked on the rendered text, not the HTML,
// because the challenge script leaves its markers in the source after it finishes.
const CHALLENGE_TEXT = [
  'just a moment',
  'checking your browser',
  'verifying you are human',
  'enable javascript and cookies',
  'attention required',
];

async function cleared(page) {
  try {
    const text = await page.evaluate(() => (document.body && document.body.innerText || '').slice(0, 4000).toLowerCase());
    const title = await page.title();
    if (/just a moment/i.test(title)) return false;
    return !CHALLENGE_TEXT.some((m) => text.includes(m));
  } catch {
    // Mid-navigation: evaluate throws, the page is not settled, not cleared yet.
    return false;
  }
}

(async () => {
  const browser = await puppeteer.launch({
    executablePath: CHROMIUM,
    headless: process.env.CF_HEADFUL === '1' ? false : 'new',
    args: ['--no-sandbox', '--disable-dev-shm-usage', ...(PROXY ? [`--proxy-server=${PROXY}`] : [])],
  });
  try {
    const page = await browser.newPage();
    await page.goto(url, { waitUntil: 'domcontentloaded', timeout: TIMEOUT });

    const deadline = Date.now() + TIMEOUT;
    let ok = await cleared(page);
    while (!ok && Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 1500));
      ok = await cleared(page);
    }

    const cookies = await page.cookies();
    const keep = cookies.filter((c) => /^(cf_clearance|__cf_bm|cf_chl_)/.test(c.name));
    fs.writeFileSync(out, JSON.stringify(cookies, null, 2));

    const names = keep.map((c) => c.name);
    console.error(`[${ok ? 'ok' : 'timeout'}] title=${JSON.stringify(await page.title())} ` +
                  `cookies=${cookies.length} cf=${names.join(',') || 'none'} -> ${path.resolve(out)}`);

    if (!ok) {
      console.error('[!] challenge did not clear. The jar is kept for inspection but ' +
                    'replay will fail. Raise CF_TIMEOUT_MS or solve it headful.');
      process.exit(3);
    }
    if (!names.includes('cf_clearance')) {
      // A cleared page with no cf_clearance means this host was not challenging at all —
      // that is a result: no clearance is needed, use cfprobe.py sweep for the TLS layer.
      console.error('[i] cleared without cf_clearance — the host is not challenging. ' +
                    'Skip replay; run cfprobe.py sweep instead.');
      process.exit(4);
    }
    console.error('[ok] replay with: cfprobe.py replay --url <same-host-path> --cookies ' + out);
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error('[!] ' + e.message);
  process.exit(1);
});