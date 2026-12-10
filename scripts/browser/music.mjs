import { findBrowser, reservePort, waitForHTTP, stopProcess } from '../browser-runtime.mjs';
import { act, assertReadingPosition, checkSuiteControls } from '../browser-controls.mjs';
// SPDX-License-Identifier: AGPL-3.0-or-later
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm, mkdir } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { createServer } from 'node:net';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import AxeBuilder from '@axe-core/playwright';

const binary = process.env.SONGSTEAD_BINARY || fileURLToPath(new URL('../../bin/songstead', import.meta.url));
const directory = await mkdtemp(resolve(tmpdir(), 'songstead-music-browser-'));
const environment = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('SONGSTEAD_')));
const password = 'a-browser-test-password';
let app, browser, checks = 0;
const check = (condition, message) => { assert.ok(condition, message); checks++; if (process.env.BROWSER_PROGRESS) console.log(`Check ${checks}: ${message}`); };
const failures = [], external = [];
try {
  for (const [command, username] of [['create-owner','alice'], ['create-user','bobby']]) {
    const result = spawnSync(binary, [command,'--data-dir',directory,'--username',username,'--password-stdin'],
      { input: `${password}\n`, env: environment, encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
  }
  const port = await reservePort();
  const base = `http://127.0.0.1:${port}`;
  environment.SONGSTEAD_APPS = '[{"id":"witmoot","url":"https://suite.example.org"}]';
  app = spawn(binary, ['serve','--addr',`127.0.0.1:${port}`,'--data-dir',directory], { env: environment, stdio:['ignore','ignore','pipe'] });
  let errors = ''; app.stderr.on('data',chunk => { errors += chunk; });
  await waitForHTTP(base + '/healthz', { process: app, output: () => errors });
  check(true, 'Server became healthy');
  browser = await chromium.launch({ executablePath: await findBrowser({ required: true }) });
  async function session(username, javaScriptEnabled=true) {
    const context = await browser.newContext({ javaScriptEnabled, viewport:{width:1280,height:1000} });
    await context.route('**/*',route => {
      if (!route.request().url().startsWith(base)) { external.push(route.request().url()); return route.abort(); }
      return route.continue();
    });
    const page = await context.newPage(); page.on('pageerror',error => failures.push(error.message));
    await page.goto(`${base}/login`);
    await act(page.getByLabel('Username',{exact:true}), 'fill', username);
    await act(page.getByLabel('Password',{exact:true}), 'fill', password);
    await act(page.getByRole('button',{name:'Sign in',exact:true}), 'click');
    await page.waitForURL('**/shelf');
    return page;
  }
  const alice = await session('alice'), bobby = await session('bobby');
  await checkSuiteControls(bobby, { apps: true });
  const spacing = bobby.locator('[data-density-controls]');
  check(!await spacing.isVisible(), 'Reading spacing starts in the closed disclosure');
  await act(spacing.locator('[data-density-choice="compact"]'), 'click');
  check(await bobby.locator('html').getAttribute('data-density') === 'compact', 'Compact spacing applies');
  await bobby.reload();
  check(await bobby.locator('html').getAttribute('data-density') === 'compact', 'Compact spacing survives reload');
  check(await spacing.locator('[data-density-choice="compact"]').getAttribute('aria-pressed') === 'true', 'Selected spacing is announced');
  await act(spacing.locator('[data-density-choice="comfortable"]'), 'click');
  await bobby.getByText('Filters and display', {exact:true}).click();
  async function share(title, genre, tags, audience='members', raw=title.toLowerCase().replaceAll(' ','-'), kind='') {
    await alice.goto(`${base}/recommendations/new`);
    check(await alice.locator('details.comfy-disclosure').getAttribute('open') === null, 'Optional music fields start collapsed');
    check(await alice.locator('select[name=audience]').isVisible(), 'Audience choice stays visible');
    await act(alice.getByLabel('Music link',{exact:true}), 'fill', `https://music.example/${raw}`);
    await act(alice.getByLabel('Title, if you know it',{exact:true}), 'fill', title);
    await act(alice.getByLabel('Artist',{exact:true}), 'fill', 'Demo ensemble');
    if (kind) await act(alice.getByRole('combobox',{name:'Music kind',exact:true}), 'selectOption', kind);
    await act(alice.getByLabel('Genre',{exact:true}), 'fill', genre);
    await act(alice.getByLabel('Tags',{exact:true}), 'fill', tags);
    await act(alice.getByRole('combobox',{name:'Who can see this?',exact:true}), 'selectOption', audience);
    await act(alice.getByLabel('A note, if you like',{exact:true}), 'fill', 'Something for a quiet moment.');
    await act(alice.getByRole('button',{name:'Share recommendation',exact:true}), 'click');
    await alice.waitForURL(/\/recommendations\/\d+$/);
    return new URL(alice.url()).pathname;
  }
  const favorite = await share('Porchlight sessions','Jazz','Instrumental, warm');
  const excluded = await share('Heavy weather','Metal','Live');
  const plain = await share('Guitars after rain','Folk','Acoustic');
  const empty = await share('Late evening sketches','Ambient','Late-night');
  const privatePath = await share('Private music note','Private genre','Secret tag','person:2','porchlight-sessions');
  // Local, fictional artwork fixtures make image tests independent of provider
  // uptime. Production artwork goes through the tested fetch/normalization path.
  const seeded = spawnSync('python3',['-c',`
import sqlite3,struct,zlib,sys
from pathlib import Path
def chunk(kind,data):
    return struct.pack('!I',len(data))+kind+data+struct.pack('!I',zlib.crc32(kind+data)&0xffffffff)
def cover(colors):
    width=320; height=240
    rows=[]
    for y in range(height):
        row=bytearray()
        for x in range(width):
            band=((x//64)+(y//60))%len(colors)
            row.extend(colors[band])
        rows.append(b'\\0'+row)
    return b'\\x89PNG\\r\\n\\x1a\\n'+chunk(b'IHDR',struct.pack('!2I5B',width,height,8,2,0,0,0))+chunk(b'IDAT',zlib.compress(b''.join(rows)))+chunk(b'IEND',b'')
with sqlite3.connect(Path(sys.argv[1])/'songstead.db') as db:
    db.create_function('songstead_fold',1,lambda value: value.lower() if isinstance(value,str) else '',deterministic=True)
    for title,colors in [('Porchlight sessions',[(46,71,94),(213,177,125),(156,92,62)]),('Heavy weather',[(51,56,67),(109,126,147),(144,67,68)]),('Guitars after rain',[(51,82,68),(185,204,180),(139,148,115)])]:
        db.execute('INSERT INTO media_artwork(media_id,content) SELECT id,? FROM media WHERE title=?',(cover(colors),title))
`,directory],{encoding:'utf8'});
  assert.equal(seeded.status,0,seeded.stderr);
  await bobby.goto(`${base}/recent`);
  check(await bobby.locator('.recommendations.chips').count()===1,'Chips is the default');
  check(await bobby.locator('.tile-artwork').count()===0,'Default compact view omits large artwork');
  check(await bobby.locator('.list-artwork').count()===4,'List gives every music entry an artwork holder');
  check(await bobby.locator('.list-artwork img[src$="/thumbnail"]').count()===3,'List uses local cached thumbnails');
  for (const image of await bobby.locator('.list-artwork img').all()) await image.evaluate(img=>img.decode());
  check(await bobby.locator('.list-artwork').evaluateAll(holders=>holders.every(el=>{ const r=el.getBoundingClientRect(); return r.width===112 && r.height===84; })),'List covers stay compact');
  check(await bobby.locator('.artwork-placeholder').count()===1,'List has a missing-artwork fallback');
  check(await bobby.locator('.filter-grid:visible').count()===0,'Advanced dropdowns start collapsed');
  await bobby.getByText('Filters and display',{exact:true}).click();
  await act(bobby.getByRole('combobox',{name:'Music kind',exact:true}), 'selectOption', 'track');
  await act(bobby.getByRole('button',{name:'Apply filters',exact:true}), 'click');
  await bobby.waitForURL('**/recent?**kind=track**');
  await bobby.getByRole('heading',{name:'A quiet shelf.',exact:true}).waitFor();
  check(await bobby.locator('.list-artwork').count()===0,'Advanced kind filter excludes non-track links');
  await bobby.getByText('Filters and display',{exact:true}).click();
  await act(bobby.getByRole('combobox',{name:'Music kind',exact:true}), 'selectOption', '');
  await act(bobby.getByRole('button',{name:'Apply filters',exact:true}), 'click');
  await bobby.locator('.list-artwork').first().waitFor();
  check(await bobby.locator('.list-artwork').count()===4,'Clearing advanced filters restores list thumbnails');
  check(new URL(bobby.url()).searchParams.get('discovery')==='preferences','Advanced filters preserve discovery mode');
  if (!await bobby.locator('.browse-options').evaluate(node => node.open)) await bobby.getByText('Filters and display',{exact:true}).click();
  await act(bobby.getByRole('link',{name:'Tiles',exact:true}), 'click');
  await bobby.waitForURL('**/recent?**');
  await bobby.locator('.recommendations.tiles').waitFor();
  check(await bobby.locator('.tile-artwork').count()===4,'Tile view preserves all shared music');
  check(!(await bobby.locator('main').innerText()).includes('Private genre'),'Private labels stay outside Recent');
  check(await bobby.locator('.tile-artwork img[src$="/thumbnail"]').count()===3,'Tiles use local cached artwork');
  check(await bobby.locator('.artwork-placeholder').count()===1,'Missing artwork has a fallback');
  for (const image of await bobby.locator('.tile-artwork img[src$="/thumbnail"]').all()) {
    await image.scrollIntoViewIfNeeded();
    await image.evaluate(async element => { await element.decode(); });
  }
  check(await bobby.locator('.tile-artwork img[src$="/thumbnail"]').evaluateAll(images=>images.every(img=>img.complete && img.naturalWidth===320)),'Cached covers render');
  await act(bobby.getByRole('link',{name:'Your settings',exact:true}), 'click');
  await bobby.waitForURL('**/account');
  check(await bobby.getByRole('heading',{name:'Your settings',exact:true}).count()===1,'Settings link leads to clearly named page');
  await act(bobby.getByRole('navigation',{name:'Your settings sections',exact:true}).getByRole('link',{name:'Genres & tags',exact:true}), 'click');
  check(new URL(bobby.url()).hash==='#discovery-preferences','Settings shortcuts reach the relevant section');
  await act(bobby.getByRole('combobox',{name:'Spoiler preference',exact:true}), 'selectOption', 'spoiler-free');
  await act(bobby.getByRole('button',{name:'Save spoiler preference',exact:true}), 'click');
  await bobby.waitForURL('**/account?saved=annotations*');
  check((await bobby.getByRole('status').innerText()).includes('Spoiler preference saved'),'Account spoiler save confirmed');
  await act(bobby.getByLabel('Exclude genres',{exact:true}), 'fill', 'metal');
  await act(bobby.getByLabel('Prefer tags',{exact:true}), 'fill', 'instrumental');
  await act(bobby.getByRole('button',{name:'Save discovery preferences',exact:true}), 'click');
  await bobby.waitForURL('**/account?saved=discovery*');
  check((await bobby.getByRole('status').innerText()).includes('Discovery preferences saved'),'Discovery save confirmed');
  await bobby.goto(`${base}/recent?layout=tiles`);
  check(!(await bobby.locator('main').innerText()).includes('Heavy weather'),'Excluded genre disappears');
  check((await bobby.locator('.recommendations h3').first().innerText())==='Porchlight sessions','Preferred tag surfaces an older share');
  await act(bobby.getByRole('link',{name:'All music',exact:true}), 'click');
  await bobby.waitForURL('**/recent?**');
  await bobby.getByRole('heading',{name:'Heavy weather',exact:true}).first().waitFor();
  check((await bobby.locator('.recommendations h3').first().innerText())==='Late evening sketches','All music restores chronology');
  await bobby.goto(base+favorite);
  check(await bobby.getByRole('combobox',{name:'Spoiler preference',exact:true,includeHidden:true}).inputValue()==='spoiler-free','Account preference applies on music pages');
  await act(bobby.getByRole('combobox',{name:'Listening status',exact:true}), 'selectOption', 'listened');
  await act(bobby.getByRole('button',{name:'Like song',exact:true}), 'click');
  await bobby.waitForURL(`**${favorite}?saved=like*`);
  check(await bobby.getByRole('button',{name:'Unlike song',exact:true}).getAttribute('aria-pressed')==='true','Song like is saved privately');
  await bobby.goto(base+privatePath);
  check(await bobby.getByRole('button',{name:'Unlike song',exact:true}).count()===1,'Song like follows URL duplicates across recommendation contexts');
  await bobby.goto(`${base}/shelf?liked=1`);
  check(await bobby.locator('[data-song-id]').count()===1,'Liked songs filter groups duplicate recommendations');
  await bobby.goto(base+favorite);
  await act(bobby.getByRole('combobox',{name:'Listening status',exact:true}), 'selectOption', 'listened');
  await act(bobby.getByRole('textbox',{name:'Personal notes',exact:true}), 'fill', 'Private listening thought');
  await act(bobby.getByRole('button',{name:'Save your reaction',exact:true}), 'click');
  await bobby.waitForURL(`**${favorite}?saved=feedback*`);
  await bobby.getByRole('status').waitFor();
  check((await bobby.getByRole('status').innerText())==='Listening feedback saved.','Listening save visibly confirmed');
  check(await bobby.getByRole('status').evaluate(el=>{ const r=el.getBoundingClientRect(); return r.top>=0 && r.bottom<=innerHeight; }),'Confirmation is in the viewport');
  await act(bobby.getByRole('textbox',{name:'Personal notes',exact:true}), 'fill', 'Unsaved edit');
  check(await bobby.getByRole('status').count()===0,'Editing clears stale save confirmation');
  await bobby.goto(base+favorite);
  check(await bobby.getByRole('textbox',{name:'Personal notes',exact:true}).inputValue()==='Private listening thought','Feedback persists without saving the draft');
  await alice.goto(base+favorite);
  check(await alice.getByRole('button',{name:'Like song',exact:true}).count()===1,'Song likes stay private to each member');
  check(await alice.getByRole('textbox',{name:'Personal notes',exact:true}).inputValue()==='','Private feedback is absent for sender');
  await act(alice.getByLabel('Genre',{exact:true}), 'fill', 'New jazz');
  await act(alice.getByRole('button',{name:'Save genre and tags',exact:true}), 'click');
  await alice.waitForURL(`**${favorite}?saved=labels*`);
  check((await alice.getByRole('status').innerText())==='Genre and tags saved.','Label edits confirmed');
  await bobby.goto(`${base}/recent?layout=tiles&discovery=all`);
  await bobby.locator('details.browse-options > summary').click();
  await act(bobby.getByRole('link',{name:'Acoustic',exact:true}).first(), 'click');
  await bobby.waitForURL('**/recent?**tag=Acoustic**');
  check(await bobby.locator('.recommendations.tiles').count()===1,'Tag picker preserves tile layout');
  check(await bobby.locator('.recommendation-copy').count()===1,'Tag picker filters immediately');
  if (!await bobby.locator('.browse-options').evaluate(node => node.open)) await bobby.getByText('Filters and display',{exact:true}).click();
  await act(bobby.getByRole('link',{name:'List',exact:true}), 'click');
  await bobby.locator('.recommendations.chips').waitFor();
  check(new URL(bobby.url()).searchParams.get('tag')==='Acoustic','Layout switch preserves tag filter');
  const native = await session('bobby',false);
  await native.goto(`${base}/recent?discovery=all`);
  if (!await native.locator('.browse-options').evaluate(node => node.open)) await native.getByText('Filters and display',{exact:true}).click();
  await act(native.getByRole('link',{name:'Tiles',exact:true}), 'click');
  await native.locator('.recommendations.tiles').waitFor();
  check(await native.locator('.tile-artwork').count()===4,'Native layout switch needs no Browse click');
  await native.goto(base+plain);
  await act(native.getByRole('textbox',{name:'Personal notes',exact:true}), 'fill', 'Saved without JavaScript');
  await act(native.getByRole('button',{name:'Save your reaction',exact:true}), 'click');
  await native.waitForURL(`**${plain}?saved=feedback*`);
  check((await native.getByRole('status').innerText())==='Listening feedback saved.','Native feedback confirmation works');
  await native.goto(`${base}/account`);
  await act(native.getByRole('combobox',{name:'Spoiler preference',exact:true}), 'selectOption', 'hidden');
  await act(native.getByRole('button',{name:'Save spoiler preference',exact:true}), 'click');
  await native.waitForURL('**/account?saved=annotations*');
  check(await native.getByRole('combobox',{name:'Spoiler preference',exact:true}).inputValue()==='hidden','Native account preference persists');
  for (const member of [bobby,native]) {
    await member.goto(base+plain);
    await act(member.getByRole('combobox',{name:'Listening status',exact:true}), 'selectOption', 'saved');
    await act(member.getByRole('button',{name:'Save your reaction',exact:true}), 'click');
    await member.waitForURL(`**${plain}?saved=feedback*`);
    await member.goto(base+'/queue');
    await act(member.getByRole('searchbox',{name:'Find music in your queue',exact:true}), 'fill', 'GUITARS');
    await act(member.getByRole('button',{name:'Search queue',exact:true}), 'click');
    await member.waitForURL('**/queue?q=GUITARS');
    check(await member.getByRole('link',{name:'Download full queue',exact:true}).isVisible(),'Filtering preserves full queue export');
    await member.getByRole('link',{name:'Guitars after rain',exact:true}).click();
    await member.getByRole('link',{name:'Back to your listening queue',exact:true}).click();
    await member.waitForURL(url => url.pathname === '/queue' && /^#song-/.test(url.hash));
    check(new URL(member.url()).searchParams.get('q')==='GUITARS','Queue Back keeps the search');
    check(await member.locator(':target').getByRole('link',{name:'Guitars after rain',exact:true}).count()===1,'Queue Back returns to the original song');
    await act(member.locator(':target').getByRole('button', {name:'Mark listened', exact:true}), 'click');
    await member.waitForURL('**/queue?q=GUITARS#queue-tracks');
    await member.getByText('No music in your queue matches these words.', {exact:true}).waitFor();
    await member.goto(base+plain);
    check(await member.getByRole('combobox', {name:'Listening status', exact:true}).inputValue()==='listened','Finishing in the queue updates the song');
  }
  await native.goto(base+'/queue');
  await native.getByRole('link', {name:'Add to my queue', exact:true}).click();
  await native.getByLabel('Music link', {exact:true}).fill('https://music.example/personal-fixture');
  await native.getByLabel('A note, if you like', {exact:true}).fill('For my own queue');
  await native.getByRole('button', {name:'Add to my queue', exact:true}).click();
  await native.waitForURL('**/queue');
  check(await native.locator('a[href="https://music.example/personal-fixture"]').isVisible(),'A private link added without JavaScript can be opened from the queue');
  await native.getByRole('link', {name:'Add to my queue', exact:true}).click();
  await native.getByLabel('Music link', {exact:true}).fill('https://music.example/another-fixture');
  await native.getByRole('button', {name:'Add to my queue', exact:true}).click();
  await native.waitForURL('**/queue');
  await native.goto(base+'/queue?q=personal-fixture');
  await native.getByRole('button', {name:'Move to top', exact:true}).click();
  await native.waitForURL(url => url.pathname === '/queue' && url.search === '' && /^#song-/.test(url.hash));
  check(await native.locator(':target').getByText('Up next', {exact:true}).isVisible(),'Moving from search brings the track to the front');


  await alice.goto(base+'/playlists');
  await alice.getByLabel('New playlist name').fill('Evening listening');
  await act(alice.getByRole('button',{name:'Create private playlist'}),'click');
  await alice.waitForURL(/\/playlists\/\d+$/);
  const playlistURL = alice.url();
  for (const path of [favorite,plain]) {
    await alice.goto(base+path);
    await alice.getByText('Add to playlist',{exact:true}).click();
    await alice.getByLabel('Playlist',{exact:true}).selectOption({label:'Evening listening'});
    await act(alice.getByRole('button',{name:'Add track'}),'click');
    await alice.waitForURL(url => url.searchParams.get('saved')==='playlist');
  }
  await alice.goto(playlistURL);
  const playlistTracks = alice.locator('#playlist-tracks .playlist-track');
  assert.deepEqual(await playlistTracks.locator('strong').allTextContents(), ['Porchlight sessions','Guitars after rain']);
  const firstTrack = await playlistTracks.first().boundingBox();
  await playlistTracks.nth(1).locator('.playlist-grip').dragTo(playlistTracks.first(), {
    targetPosition:{x:Math.min(30,firstTrack.width/2),y:12},
  });
  await alice.waitForURL(url => url.hash.startsWith('#track-'));
  assert.deepEqual(await playlistTracks.locator('strong').allTextContents(), ['Guitars after rain','Porchlight sessions']);
  check(true,'Dragging a playlist track persists its new order');

  const noScriptOwner = await session('alice',false);
  await noScriptOwner.goto(playlistURL);
  await noScriptOwner.getByRole('button',{name:'Move Porchlight sessions up',exact:true}).click();
  await noScriptOwner.waitForURL(url => url.hash.startsWith('#track-'));
  assert.deepEqual(await noScriptOwner.locator('#playlist-tracks strong').allTextContents(),['Porchlight sessions','Guitars after rain']);
  check(true,'Keyboard and no-script playlist ordering persists');
  await noScriptOwner.context().close();

  await alice.goto(playlistURL);
  await alice.getByText('Playlist settings',{exact:true}).click();
  await alice.getByLabel('Share with').selectOption({label:'bobby'});
  await act(alice.getByRole('button',{name:'Save playlist settings'}),'click');
  await alice.getByText('Shared playlist',{exact:true}).waitFor();
  await bobby.goto(playlistURL);
  check(await bobby.getByRole('heading',{name:'Evening listening'}).isVisible(),'Friend can open the shared playlist');
  await act(bobby.getByRole('button',{name:'Add playlist to queue'}),'click');
  await bobby.waitForURL('**/queue');
  await alice.goto(base+favorite);
  await alice.getByText('Other ways to listen',{exact:true}).click();
  await alice.getByLabel('Another link to the same recording').fill('https://music.apple.com/us/album/porchlight');
  await act(alice.getByRole('button',{name:'Add listening link'}),'click');
  await alice.waitForURL(url=>url.searchParams.get('saved')==='alternate');
  await bobby.goto(base+favorite);
  await bobby.getByText('Other ways to listen',{exact:true}).click();
  check(await bobby.locator('#alternate-links a[href="https://music.apple.com/us/album/porchlight"]').isVisible(),'Recipient can choose a different service');

  // Only Songstead accounts are provisioned here. Local/Both must let these
  // members participate, while Witmoot mode requires its separate account.
  await bobby.goto(base+favorite);
  await act(bobby.getByRole('textbox',{name:'Your comment',exact:true}), 'fill', 'A conversation before changing modes');
  await act(bobby.getByRole('button',{name:'Add comment',exact:true}), 'click');
  await bobby.getByText('A conversation before changing modes',{exact:true}).waitFor();
  for (const mode of ['witmoot','both','songstead']) {
    await alice.goto(`${base}/admin/settings`);
    await act(alice.getByLabel('Public Songstead address'), 'fill', base);
    await act(alice.getByLabel('Witmoot address'), 'fill', 'https://boards.example.org/forum');
    await act(alice.getByRole('combobox',{name:'Where can people comment?',exact:true}), 'selectOption', mode);
    await act(alice.getByRole('button',{name:'Save settings',exact:true}), 'click');
    await alice.waitForURL('**/admin/settings?saved=1');
    for (const member of [bobby,native]) {
      await member.goto(base+favorite);
      check(await member.getByText('A conversation before changing modes',{exact:true}).count()===1,`Earlier comments remain readable in ${mode}`);
      check(await member.getByRole('button',{name:'Add comment',exact:true}).count()===(mode==='witmoot'?0:1),`Comment form follows ${mode} with JS ${member===bobby}`);
      check(await member.getByRole('button',{name:'Prepare a Witmoot discussion',exact:true}).count()===(mode==='songstead'?0:1),`Handoff follows ${mode} with JS ${member===bobby}`);
      if (mode==='witmoot') {
        check((await member.locator('main').innerText()).includes('Ask your host for an invitation'),'Witmoot-only mode explains access for members without accounts');
      }
    }
    if (mode!=='witmoot') {
      await act(native.getByRole('textbox',{name:'Your comment',exact:true}), 'fill', `Local participation in ${mode}`);
      await act(native.getByRole('button',{name:'Add comment',exact:true}), 'click');
      await native.getByText(`Local participation in ${mode}`,{exact:true}).waitFor();
      check(true,`No Witmoot account needed to comment in ${mode}`);
    } else {
      await act(bobby.getByRole('button',{name:'Prepare a Witmoot discussion',exact:true}), 'click');
      await bobby.getByRole('heading',{name:'A discussion, if you like',exact:true}).waitFor();
      check((await bobby.locator('main').innerText()).includes('Witmoot needs its own account'),'Draft review explains separate identity');
      check((await bobby.getByRole('link',{name:'Continue to Witmoot',exact:true}).getAttribute('href')).startsWith('https://boards.example.org/forum/share?'),'Handoff respects the configured Witmoot path');
    }
  }

  // Deterministic preview responses exercise the real compose code without
  // relying on an external provider. The server fetcher has separate tests.
  const tinyPNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/l9sAAAAASUVORK5CYII=','base64');
  await alice.route('**/recommendations/preview',async route => {
    await route.fulfill({contentType:'application/json',body:JSON.stringify({status:'ready',title:'Preview title <script>',artist:'Preview artist',artwork:tinyPNG.toString('base64')})});
  });
  await alice.goto(`${base}/recommendations/new`);
  await act(alice.getByLabel('Music link',{exact:true}), 'fill', 'https://youtu.be/dQw4w9WgXcQ');
  await alice.getByText('Music preview ready.',{exact:true}).waitFor();
  check(await alice.getByLabel('Title, if you know it',{exact:true}).inputValue()==='Preview title <script>','Preview auto-fills optional metadata as text');
  await alice.locator('[data-preview-artwork]').evaluate(img=>img.decode());
  check(await alice.locator('[data-preview-artwork]').evaluate(img=>img.naturalWidth===1),'Pasted link generates thumbnail before sharing');
  await act(alice.getByLabel('Title, if you know it',{exact:true}), 'fill', 'My own title');
  await act(alice.getByLabel('Music link',{exact:true}), 'fill', 'https://youtu.be/aaaaaaaaaaa');
  await alice.getByText('Music preview ready.',{exact:true}).waitFor();
  check(await alice.getByLabel('Title, if you know it',{exact:true}).inputValue()==='My own title','Preview preserves manual edits');
  check(await alice.locator('main script').count()===0,'Provider text never becomes executable HTML');
  await alice.unroute('**/recommendations/preview');
  await alice.route('**/recommendations/preview',async route => {
    const raw=new URLSearchParams(route.request().postData()).get('url');
    if (raw.includes('dQw4w9WgXcQ')) await new Promise(done=>setTimeout(done,1000));
    await route.fulfill({contentType:'application/json',body:JSON.stringify({status:'ready',title:raw.includes('dQw4w9WgXcQ')?'Stale preview':'Current preview',artist:'',artwork:tinyPNG.toString('base64')})}).catch(()=>{});
  });
  await alice.goto(`${base}/recommendations/new`);
  const first=alice.waitForRequest(request=>request.url().endsWith('/recommendations/preview'));
  await act(alice.getByLabel('Music link',{exact:true}), 'fill', 'https://youtu.be/dQw4w9WgXcQ');
  await first;
  await act(alice.getByLabel('Music link',{exact:true}), 'fill', 'https://youtu.be/aaaaaaaaaaa');
  await alice.getByText('Current preview',{exact:true}).waitFor();
  await alice.waitForTimeout(1200);
  check(await alice.getByLabel('Title, if you know it',{exact:true}).inputValue()==='Current preview','Late response cannot replace newer link preview');
  await alice.unroute('**/recommendations/preview');
  let polling=0;
  await bobby.route(`**${empty}/preview`,route => route.fulfill({contentType:'application/json',body:JSON.stringify({title:'Late evening sketches',artist:'Demo ensemble',image:++polling>1?`${favorite}/thumbnail`:'',pending:polling<2})}));
  await bobby.goto(`${base}/recent?layout=tiles&discovery=all`);
  await bobby.locator(`[data-music-card=\"${empty.split('/').at(-1)}\"] .tile-artwork img[src$=\"/thumbnail\"]`).waitFor();
  check(polling>=2,'Pending artwork appears without a full-page reload');
  polling=0;
  await bobby.goto(`${base}/recent?discovery=all`);
  await bobby.locator(`[data-music-card="${empty.split('/').at(-1)}"] .list-artwork img[src$="/thumbnail"]`).waitFor();
  check(polling>=2,'Pending artwork also refreshes in list view');
  await bobby.unroute(`**${empty}/preview`);
  const embedSeed=spawnSync('python3',['-c',`import sqlite3,sys
from pathlib import Path
with sqlite3.connect(Path(sys.argv[1])/'songstead.db') as db:
    db.create_function('songstead_fold',1,lambda value: value.lower() if isinstance(value,str) else '',deterministic=True)
    db.execute("UPDATE media SET video_id='dQw4w9WgXcQ' WHERE title='Late evening sketches'")`,directory],{encoding:'utf8'});
  assert.equal(embedSeed.status,0,embedSeed.stderr);
  let playerReferer;
  await alice.route('https://www.youtube-nocookie.com/embed/**',async route => {
    playerReferer=(await route.request().allHeaders()).referer;
    await route.fulfill({contentType:'text/html',body:'<!doctype html><title>Player fixture</title>'});
  });
  await alice.goto(base+empty);
  await alice.getByText('Show YouTube player',{exact:true}).click();
  await alice.waitForFunction(()=>document.querySelector('.embed').open);
  for (let n=0;n<40 && !playerReferer;n++) await alice.waitForTimeout(100);
  check(playerReferer===base+'/','YouTube receives origin-only referrer even with no-referrer response header');
  check(await alice.getByRole('link',{name:'Open music link',exact:true}).getAttribute('target')==='_blank','Music links open a new tab');
  await alice.unroute('https://www.youtube-nocookie.com/embed/**');
  await alice.goto(`${base}/account`);
  const oneGIF=Buffer.from('R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7','base64');
  const animatedGIF=Buffer.concat([oneGIF.subarray(0,19),oneGIF.subarray(19,-1),oneGIF.subarray(19,-1),Buffer.from([0x3b])]);
  await act(alice.getByLabel('Picture',{exact:true}), 'setInputFiles', {name:'avatar.gif',mimeType:'image/gif',buffer:animatedGIF});
  await act(alice.getByRole('button',{name:'Save profile picture',exact:true}), 'click');
  await alice.waitForURL('**/account?saved=picture*');
  let picture=await bobby.request.get(`${base}/users/1/picture`);
  check(picture.headers()['content-type']==='image/gif','Animated account picture is preserved');
  await bobby.goto(`${base}/account`);
  await bobby.getByLabel('Play animated profile pictures',{exact:true}).uncheck();
  await act(bobby.getByRole('button',{name:'Save animation preference',exact:true}), 'click');
  await bobby.waitForURL('**/account?saved=animation*');
  picture=await bobby.request.get(`${base}/users/1/picture`);
  check(picture.headers()['content-type']==='image/png','Disabling animation serves the still image');
  const reduced=await alice.request.get(`${base}/users/1/picture?still=1`);
  check(reduced.headers()['content-type']==='image/png','Reduced-motion rendition remains available');
  await alice.emulateMedia({reducedMotion:'reduce'});
  await alice.reload();
  check(await alice.locator('#profile-picture .avatar img').evaluate(img=>img.currentSrc.endsWith('picture?still=1')),'Browser reduced-motion setting selects the still picture');
  await alice.emulateMedia({reducedMotion:'no-preference'});
  await act(alice.getByRole('button',{name:'Remove profile picture',exact:true}), 'click');
  await alice.waitForURL('**/account?saved=picture*');
  picture=await bobby.request.get(`${base}/users/1/picture`);
  check(picture.headers()['content-type']==='image/png','Removing the picture restores a still fallback');

  // Comment activity uses the explicit shared audience and never private feedback.
  const feedSong = await share('A song with reactions','Jazz','Warm','members','feed-song','track');
  await bobby.goto(base+feedSong);
  const feedCSRF = await bobby.locator('input[name="csrf"]').first().inputValue();
  for (let i=0; i<27; i++) {
    const response=await bobby.request.post(base+feedSong+'/comments',{form:{csrf:feedCSRF,body:`Visible feed reaction ${String(i).padStart(2,'0')}`},maxRedirects:0});
    assert.equal(response.status(),303);
  }
  for (const [path,body] of [[feedSong,'SECRET feed annotation at 0:40'],[privatePath,'SECRET private feed conversation']]) {
    const response=await bobby.request.post(base+path+'/comments',{form:{csrf:feedCSRF,body},maxRedirects:0});
    assert.equal(response.status(),303);
  }
  const preference=await bobby.request.post(base+'/account/annotations',{form:{csrf:feedCSRF,mode:'hidden'},maxRedirects:0});
  assert.equal(preference.status(),303);
  for (const member of [bobby,native]) {
    await member.goto(base+'/recent');
    await act(member.getByRole('link',{name:'Comments',exact:true}), 'click');
    await member.waitForURL('**/recent/comments');
    check(await member.locator('.comment-activity').count()===25,'Feed pages contain 25 visible comments');
    check(!(await member.locator('main').innerText()).includes('SECRET'),'Private and hidden comments never render in the feed');
    await member.getByText('Visible feed reaction 26',{exact:true}).waitFor();
    check(await member.locator('.comment-artwork img').count()===25,'Comment cards include artwork or local fallbacks');
    await act(member.getByRole('link',{name:'Older comments',exact:true}), 'click');
    await member.waitForURL('**/recent/comments?before=*');
    await member.getByText('Visible feed reaction 00',{exact:true}).waitFor();
    check(!(await member.locator('main').innerText()).includes('Visible feed reaction 26'),'Older pages do not repeat newer reactions');
    await act(member.getByRole('link',{name:'Newest comments',exact:true}), 'click');
    await member.waitForURL('**/recent/comments');
    await act(member.getByRole('link',{name:'View comment & conversation',exact:true}).first(), 'click');
    await member.waitForURL(/\/recommendations\/\d+\?return_to=[^#]+#comment-\d+$/);
    const target=new URL(member.url()).hash;
    check((await member.locator(target).innerText()).includes('Visible feed reaction 26'),'Feed links reach the exact conversation comment');
    const back = member.getByRole('link',{name:'Back to recent comments',exact:true});
    await back.click();
    await member.waitForURL(url => url.pathname === '/recent/comments' && /^#recent-comment-/.test(url.hash));
    const row = member.locator('li[id^="recent-comment-"]').nth(8);
    const rowID = await row.getAttribute('id');
    await row.getByRole('link',{name:'View comment & conversation',exact:true}).click();
    await back.click();
    await assertReadingPosition(member, '#' + rowID);

  }
  await bobby.goto(base+feedSong);
  await act(bobby.getByRole('combobox',{name:'Spoiler preference',exact:true,includeHidden:true}), 'selectOption', 'immediate');
  await act(bobby.getByRole('button',{name:'Save preference',exact:true}), 'click');
  await bobby.getByRole('status').waitFor();
  await bobby.goto(base+'/recent/comments');
  await bobby.getByText('SECRET feed annotation at 0:40',{exact:true}).waitFor();
  check(!(await bobby.locator('main').innerText()).includes('SECRET private feed conversation'),'Immediate annotation mode keeps private comments out');

  // Search navigation and results work through HTMX and native GET forms.
  for (const member of [bobby,await session('bobby',false)]) {
    await member.goto(`${base}/recent`);
    await act(member.getByRole('link',{name:'Search',exact:true}), 'click');
    await member.waitForURL('**/search');
    await act(member.getByLabel('Search words',{exact:true}), 'fill', 'Jazz');
    await act(member.getByRole('button',{name:'Search',exact:true}), 'click');
    await member.waitForURL('**/search?**');
    check(await member.getByRole('heading',{name:'Porchlight sessions',exact:true}).count()===1,'Search finds music with native and boosted forms');
    check(await member.locator('.list-artwork img[src$="/thumbnail"]').count()>0,'Search results include thumbnails');
    await act(member.getByLabel('Search in',{exact:true}), 'selectOption', 'comments');
    await act(member.getByLabel('Search words',{exact:true}), 'fill', 'no-matching-comment');
    await act(member.getByRole('button',{name:'Search',exact:true}), 'click');
    await member.getByRole('heading',{name:'No matching comments.',exact:true}).waitFor();
    check((await member.locator('main').innerText()).includes('spoiler preference'),'Search explains comment visibility');
    for (const width of [320,390,1280]) {
      await member.setViewportSize({width,height:900});
      check(await member.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'Search fits narrow screens');
    }
    if (member===bobby) {
      const audit=await new AxeBuilder({page:member}).withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
      check(audit.violations.length===0,'Search has no accessibility violations');
    }
  }
  // Optional member profiles work through HTMX and ordinary browser forms.
  for (const member of [bobby,native]) {
    await member.goto(base+'/account');
    await act(member.getByLabel('Name (optional)',{exact:true}), 'fill', 'A demo name');
    await act(member.getByLabel('Bio (optional)',{exact:true}), 'fill', 'A short bio.\nMusic, books and rainy walks.');
    await act(member.locator('input[name="profile_link_label"]').first(), 'fill', 'My music');
    await act(member.locator('input[name="profile_link_url"]').first(), 'fill', 'https://music.example.org/');
    await act(member.getByRole('button',{name:'Save profile',exact:true}), 'click');
    await member.waitForURL('**/account?saved=profile*');
    await member.getByRole('status').filter({hasText:'Profile saved.'}).waitFor();
    check(await member.getByLabel('Name (optional)',{exact:true}).inputValue()==='A demo name','Profile name survives save');
    await act(member.getByRole('link',{name:'View your profile',exact:true}), 'click');
    await member.waitForURL('**/members/2');
    check(await member.getByRole('heading',{name:'bobby',exact:true}).count()===1,'Username remains the profile identity');
    const link=member.getByRole('link',{name:'My music',exact:true});
    check(await link.getAttribute('target')==='_blank' && (await link.getAttribute('rel')).includes('noopener'),'Profile links open safely');
    check((await member.locator('main').innerText()).includes('Music, books and rainy walks.'),'Profile bio is visible');
    await act(member.getByRole('link',{name:'Edit your profile',exact:true}), 'click');
    await member.waitForURL('**/account#your-profile');
  }
  await alice.goto(base+'/members/2');
  check(await alice.getByRole('link',{name:'Edit your profile',exact:true}).count()===0,'Members cannot edit someone else’s profile');
  await bobby.goto(base+'/recent/comments');
  await act(bobby.locator('.comment-copy strong a').first(), 'click');
  await bobby.waitForURL('**/members/2');
  check((await bobby.locator('main').innerText()).includes('A demo name'),'Comment authors lead to profiles');

  await share('Porchlight sessions','New jazz','Instrumental, warm','members','porchlight-sessions');
  await bobby.goto(`${base}/recent?discovery=all`);
  const song = bobby.locator('[data-song-id]').filter({has:bobby.getByRole('heading',{name:'Porchlight sessions',exact:true})});
  check(await song.count()===1,'Duplicate URL recommendations share one card by default');
  check(await song.locator('.recommendation-copy').count()===2,'Grouped card preserves both recommendation entries');
  check(await song.locator('time[datetime]').count()===2,'Every recommendation keeps its date');
  check(await song.getByRole('button',{name:'Unlike song',exact:true}).count()===1,'Grouped song has one private like control');
  await act(song.getByRole('button',{name:'Unlike song',exact:true}), 'click');
  await bobby.waitForURL('**/recent?discovery=all');
  await bobby.goto(`${base}/shelf?liked=1`);
  check(await bobby.locator('[data-song-id]').count()===0,'Unlike removes the song from liked songs across duplicates');

  for (const javaScriptEnabled of [true,false]) {
    const post = await share('A post to correct','Metal','New');
    const author = javaScriptEnabled ? alice : await session('alice',false);
    await bobby.goto(base+post);
    check(await bobby.getByRole('link',{name:'Edit post',exact:true}).count()===0,'Other members have no post editing controls');
    await author.goto(base+post);
    await act(author.getByRole('link',{name:'Edit post',exact:true}), 'click');
    await author.waitForURL('**/edit');
    check(await author.getByLabel('Music link',{exact:true}).inputValue()==='https://music.example/a-post-to-correct','Edit form keeps the original link');
    check(await author.getByRole('combobox',{name:'Who can see this?',exact:true}).count()===0,'Editing preserves the original audience');
    await act(author.getByLabel('Title, if you know it',{exact:true}), 'fill', 'Corrected album title');
    await act(author.getByRole('combobox',{name:'Music kind',exact:true}), 'selectOption', 'album');
    await act(author.getByLabel('A note, if you like',{exact:true}), 'fill', 'Updated recommendation note');
    for (const width of [390,1280]) {
      await author.setViewportSize({width,height:1000});
      check(await author.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'Edit form fits mobile and desktop');
      if (javaScriptEnabled) {
        const audit=await new AxeBuilder({page:author}).withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
        check(audit.violations.length===0,'Edit form has no accessibility violations');
      }
    }
    await act(author.getByRole('button',{name:'Save changes',exact:true}), 'click');
    await author.waitForURL('**?saved=post');
    check((await author.getByRole('status').filter({hasText:'Post saved.'}).innerText()).includes('Post saved.'),'Post edit confirms the save');
    await bobby.goto(base+post);
    check(await bobby.getByRole('heading',{name:'Corrected album title',exact:true}).count()===1,'Other members see the corrected title');
    check((await bobby.locator('main').innerText()).includes('Updated recommendation note'),'Other members see the corrected note');
    await act(author.getByRole('link',{name:'Delete post',exact:true}), 'click');
    await author.waitForURL('**/delete');
    check(await author.getByRole('heading',{name:'Corrected album title',exact:true}).count()===1,'Deletion confirmation identifies the post');
    if (javaScriptEnabled) {
      const audit=await new AxeBuilder({page:author}).withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
      check(audit.violations.length===0,'Deletion confirmation has no accessibility violations');
    }
    await act(author.getByRole('link',{name:'Cancel',exact:true}), 'click');
    await author.waitForURL('**'+post);
    check(await author.getByRole('heading',{name:'Corrected album title',exact:true}).count()===1,'Cancel keeps the post');
    await act(author.getByRole('link',{name:'Delete post',exact:true}), 'click');
    await author.waitForURL('**/delete');
    await act(author.getByRole('button',{name:'Delete post permanently',exact:true}), 'click');
    await author.waitForURL('**/history');
    check((await bobby.request.get(base+post)).status()===404,'Confirmed deletion removes the post');
  }

  for (const [width,theme] of [[1280,'light'],[390,'dark']]) {
    await bobby.setViewportSize({width,height:1000});
    await bobby.goto(`${base}/recent?layout=tiles&discovery=all`);
    await act(bobby.getByLabel('Color theme',{exact:true}), 'selectOption', theme);
    for (const route of ['/recent?layout=tiles&discovery=all','/recent','/recent/comments','/members/2',favorite,'/account']) {
      await bobby.goto(base+route);
      check(await bobby.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`No overflow on ${route} at ${width}`);
      if (route==='/recent') {
        check(await bobby.locator('.list-artwork').evaluateAll(holders=>holders.every(el=>el.getBoundingClientRect().width===(innerWidth<=760?72:112))),`List covers adapt at ${width}`);
        await bobby.getByText('Filters and display',{exact:true}).click();
        check(await bobby.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`Expanded filters fit at ${width}`);
      }
      const result=await new AxeBuilder({page:bobby}).withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
      assert.deepEqual(result.violations.map(v=>({id:v.id,nodes:v.nodes.length})),[],`Accessibility on ${route} at ${width}`); checks++;
    }
  }
  // Monthly look back: this month so far holds the music alice shared above;
  // last month is empty. Check both at phone, tablet and desktop widths.
  await bobby.goto(`${base}/look-back`);
  const thisMonth = await bobby.locator('#look-back-month').getAttribute('max');
  check(/^\d{4}-\d{2}$/.test(thisMonth), 'The month picker offers this month');
  for (const theme of ['light','dark']) {
    await act(bobby.getByLabel('Color theme',{exact:true}), 'selectOption', theme);
    for (const width of [320,390,768,1280]) {
      await bobby.setViewportSize({width,height:1000});
      for (const route of [`/look-back?month=${thisMonth}`,'/look-back']) {
        await bobby.goto(base+route);
        check(await bobby.locator('h1').count()===1, `One month heading on ${route}`);
        check(await bobby.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`No overflow on ${route} at ${width} in ${theme}`);
        const audit=await new AxeBuilder({page:bobby}).withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
        assert.deepEqual(audit.violations.map(v=>({id:v.id,nodes:v.nodes.length})),[],`Accessibility on ${route} at ${width} in ${theme}`); checks++;
        if (process.env.SONGSTEAD_SCREENSHOT_DIR && (width===320 || width===1280)) {
          await mkdir(process.env.SONGSTEAD_SCREENSHOT_DIR,{recursive:true});
          const name=`look-back-${route.includes('month=')?'month':'empty'}-${width}-${theme}.png`;
          await bobby.screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,name),fullPage:true});
        }
      }
    }
  }
  await bobby.goto(`${base}/look-back?month=${thisMonth}`);
  check(await bobby.getByRole('heading',{name:/Everything from/}).count()===1,'This month lists its music');
  check(await bobby.locator('.look-back-row').count()>0,'Look back rows render');
  await act(bobby.getByRole('link',{name:'Shared with everyone',exact:true}),'click');
  await bobby.waitForFunction(()=>location.search.includes('audience=everyone'));
  check(await bobby.locator('[aria-current="true"]',{hasText:'Shared with everyone'}).count()===1,'The audience choice is marked');
  await act(bobby.locator('.look-back-row h3 a').first(),'click');
  await bobby.waitForURL(/\/recommendations\/\d+/);
  check(await bobby.getByRole('link',{name:/your look back/}).count()>0,'A recommendation leads back to the look back');
  // API keys: create a read key from settings, read the queue with it, check
  // the section at phone and desktop widths in both themes, then revoke it.
  await bobby.setViewportSize({width:1280,height:1000});
  await bobby.goto(`${base}/account#api-keys`);
  check(!(await bobby.getByRole('checkbox',{name:/^Read: See your listening queue/}).isChecked()),'No permission is ticked by default');
  await act(bobby.getByLabel('Key name'),'fill','Overlook on the kitchen screen');
  await act(bobby.locator('#api-key-password'),'fill',password);
  await act(bobby.getByRole('button',{name:'Create key'}),'click');
  await bobby.getByText('Choose what the key may do').waitFor();
  check(/Choose what the key may do/.test(await bobby.locator('main').innerText()),'A key without permissions is refused');
  await act(bobby.getByRole('checkbox',{name:/^Read: See your listening queue/}),'check');
  await act(bobby.locator('#api-key-password'),'fill','not-the-password');
  await act(bobby.getByRole('button',{name:'Create key'}),'click');
  await bobby.getByText("Your current password didn't match").waitFor();
  check(await bobby.locator('#new-api-key').count()===0,'A key needs the current password');
  await act(bobby.getByRole('checkbox',{name:/^Read: See your listening queue/}),'check');
  await act(bobby.locator('#api-key-password'),'fill',password);
  await act(bobby.getByRole('button',{name:'Create key'}),'click');
  await bobby.locator('#new-api-key').waitFor();
  const apiKey=await bobby.locator('#new-api-key').inputValue();
  check(/^sgs_[a-z0-9]{12}_[a-z0-9]{32}$/.test(apiKey),'The new key is shown once');
  const queueResponse=await bobby.request.get(`${base}/api/v1/queue?limit=5`,{headers:{Authorization:`Bearer ${apiKey}`}});
  const queueBody=await queueResponse.json();
  check(queueResponse.status()===200 && Array.isArray(queueBody.items) && typeof queueBody.total==='number','The key reads the queue');
  check((await bobby.request.get(`${base}/api/v1/queue`)).status()===401,'The session alone cannot read the API');
  for (const theme of ['light','dark']) {
    await act(bobby.getByLabel('Color theme',{exact:true}), 'selectOption', theme);
    for (const width of [320,390,768,1280]) {
      await bobby.setViewportSize({width,height:1000});
      await bobby.goto(`${base}/account#api-keys`);
      check(await bobby.locator('.api-key-list li').count()===1,`The key is listed at ${width}`);
      check(!(await bobby.locator('main').innerText()).includes(apiKey),'The key is not shown again');
      check(await bobby.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),`No overflow on API keys at ${width} in ${theme}`);
      const audit=await new AxeBuilder({page:bobby}).include('#api-keys').withTags(['wcag2a','wcag2aa','wcag21a','wcag21aa']).analyze();
      assert.deepEqual(audit.violations.map(v=>({id:v.id,nodes:v.nodes.length})),[],`Accessibility of API keys at ${width} in ${theme}`); checks++;
      if (process.env.SONGSTEAD_SCREENSHOT_DIR && (width===320 || width===1280)) {
        await mkdir(process.env.SONGSTEAD_SCREENSHOT_DIR,{recursive:true});
        await bobby.locator('#api-keys').screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,`api-keys-${width}-${theme}.png`)});
      }
    }
  }
  await act(bobby.getByRole('button',{name:'Revoke Overlook on the kitchen screen'}),'click');
  await bobby.getByText('Key revoked.').waitFor();
  check((await bobby.request.get(`${base}/api/v1/queue`,{headers:{Authorization:`Bearer ${apiKey}`}})).status()===401,'A revoked key stops working');
  await act(bobby.getByLabel('Color theme',{exact:true}), 'selectOption', 'light');
  await bobby.setViewportSize({width:1280,height:1000});
  if (process.env.SONGSTEAD_SCREENSHOT_DIR) {
    await mkdir(process.env.SONGSTEAD_SCREENSHOT_DIR,{recursive:true});
    await bobby.goto(`${base}/recent?layout=tiles&discovery=all`);
    await bobby.screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,'recent-tiles-mobile.png'),fullPage:true});
    await bobby.goto(`${base}/recent?discovery=all`);
    await bobby.screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,'recent-list-mobile.png'),fullPage:true});
    await bobby.setViewportSize({width:1280,height:1000});
    await act(bobby.getByLabel('Color theme',{exact:true}), 'selectOption', 'light');
    await bobby.getByText('Filters and display',{exact:true}).click();
    await bobby.screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,'recent-list-desktop.png'),fullPage:true});
    await bobby.goto(`${base}/recent?layout=tiles&discovery=all`);
    await bobby.screenshot({path:resolve(process.env.SONGSTEAD_SCREENSHOT_DIR,'recent-tiles-desktop.png'),fullPage:true});
  }
  check(external.length===0,`Artwork makes no external browser requests: ${external}`);
  assert.deepEqual(failures,[],'No browser runtime errors');
  console.log(`Passed ${checks} music and preferences browser checks.`);
} finally {
  if (browser) await browser.close();
  await stopProcess(app);
  await rm(directory,{recursive:true,force:true});
}
