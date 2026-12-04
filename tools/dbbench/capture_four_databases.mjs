// Tests only installed Google Chrome; never launches Safari or bundled Chromium.
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const {chromium}=await import(process.env.PLOST_PLAYWRIGHT_MODULE||'playwright');
const dir=path.resolve(process.argv[2]);
const browser=await chromium.launch({channel:'chrome',headless:true});
const page=await browser.newPage({viewport:{width:1200,height:1000},deviceScaleFactor:1});
const errors=[];page.on('pageerror',e=>errors.push(String(e)));
await mkdir(path.join(dir,'checks'),{recursive:true});
let checked=0;
for(const file of ['index.html','personal.html']){
 await page.goto(pathToFileURL(path.join(dir,file)).href);await page.waitForFunction(()=>window.benchmarkReady===true);
 const metrics=await page.locator('#metric option').evaluateAll(nodes=>nodes.map(n=>n.value));
 for(const lang of ['zh','en'])for(const theme of ['light','dark'])for(const size of [100000,1000000,3000000])for(const metric of metrics){
  await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size,metric});
  if(await page.locator('#values tr').count()!==(file==='index.html'?4:3))throw Error('Incorrect comparison rows');checked++;
 }
 await page.locator('[data-size="1000000"]').click();await page.selectOption('#metric','trend_30d');
 if(!(await page.locator('#chart-title').textContent()).includes('1,000,000'))throw Error('Size selector failed');
 await page.locator('#language').click();await page.locator('#theme').click();await page.waitForTimeout(700);
 for(const width of [1200,768,360])for(const theme of ['light','dark'])for(const lang of ['zh','en']){
  await page.setViewportSize({width,height:1000});
  await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size:3000000,metric:'summary_30d'});
  await page.waitForTimeout(80);
  if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1))throw Error('Horizontal overflow');
  if(width!==768)await page.screenshot({path:path.join(dir,'checks',`${file==='index.html'?'four':'personal'}-${width}-${theme}-${lang}.png`),fullPage:true});
 }
 await page.setViewportSize({width:1200,height:1000});
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang:'zh',theme:'light',size:3000000,metric:file==='index.html'?'summary_30d':'app_ingest_64'});
 const promise=page.waitForEvent('download');await page.locator('#download').click();await(await promise).saveAs(path.join(dir,file==='index.html'?'plost-four-query-detail.png':'plost-personal-ingestion.png'));
 for(const [metric,name] of (file==='index.html'?[['bulk_shuffled_16384','plost-four-bulk-detail.png']]:[['summary_buffer_peak','plost-personal-memory.png'],['mixed_summary_30d','plost-personal-mixed.png']])){
  await page.evaluate(opts=>window.setBenchmarkView(opts),{lang:'en',theme:'light',size:3000000,metric});
  const d=page.waitForEvent('download');await page.locator('#download').click();await(await d).saveAs(path.join(dir,name));
 }
 await page.emulateMedia({reducedMotion:'reduce'});await page.selectOption('#metric','trend_30d');
 await page.emulateMedia({reducedMotion:'no-preference'});
}
await page.goto(pathToFileURL(path.join(dir,'index.html')).href);await page.waitForFunction(()=>window.benchmarkReady===true);
const data=JSON.parse(await readFile(path.join(dir,'four-engines.json'),'utf8'));
for(const lang of ['zh','en'])for(const theme of ['light','dark']){
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size:3000000,metric:'summary_30d'});
 const url=await page.evaluate(({data,lang,theme})=>{
  const dark=theme==='dark',paper=dark?'#181818':'#ffffff',ink=dark?'#f1f1f3':'#202024',muted=dark?'#b3b3bc':'#60606b',line=dark?'#3a3a40':'#e4e4e7';
  const colors=dark?['#bc9bff','#69baf0','#eab46b','#76c9a8']:['#7652d6','#287db4','#b16d15','#238367'];
  const engines=['sqlite','duckdb_6','clickhouse_6','postgres'],names=['SQLite','DuckDB','ClickHouse','PostgreSQL'];
  const find=(e,key)=>data.records.find(r=>r.engine===e&&r.rows===3000000&&r.metric===key);
  const canvas=document.createElement('canvas');canvas.width=1800;canvas.height=1620;const ctx=canvas.getContext('2d');
  ctx.fillStyle=paper;ctx.fillRect(0,0,1800,1620);ctx.fillStyle=ink;ctx.font='600 26px system-ui';ctx.fillText('Plost / Four database measurements',60,60);
  ctx.font='600 44px system-ui';ctx.fillText(lang==='zh'?'300 万条事件，四种数据库。':'3 million events. Four databases.',60,132);
  ctx.fillStyle=muted;ctx.font='22px system-ui';ctx.fillText(lang==='zh'?'相同输入 · 精确报告一致 · DuckDB/CH 最多 6 查询线程，PG 自动并行':'Identical input · Exact reports match · DuckDB/CH up to 6 query threads; PG auto-parallel',60,180);
  engines.forEach((e,i)=>{const x=60+i*420;ctx.fillStyle=colors[i];ctx.fillRect(x,220,12,12);ctx.fillStyle=ink;ctx.font='24px system-ui';ctx.fillText(names[i],x+24,235)});
  const keys=['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d'];
  const labels=lang==='zh'?['完整 24 小时汇总','完整 30 天汇总','页面访客榜','入口页面','访问趋势']:['Complete 24h summary','Complete 30d summary','Page visitors','Entry pages','Visit trend'];
  const plot=document.createElement('canvas');plot.width=1680;plot.height=780;
  new Chart(plot,{type:'bar',data:{labels,datasets:engines.map((e,i)=>({label:names[i],data:keys.map(k=>find(e,k).median),backgroundColor:colors[i],borderRadius:2,maxBarThickness:24}))},plugins:[{id:'exact',afterDatasetsDraw(c){const x=c.ctx;x.save();x.fillStyle=ink;x.font='500 20px system-ui';x.textBaseline='middle';x.textAlign='left';c.data.datasets.forEach((d,i)=>c.getDatasetMeta(i).data.forEach((bar,j)=>x.fillText(new Intl.NumberFormat('en-US',{maximumFractionDigits:d.data[j]<100?1:0}).format(d.data[j]),bar.x+8,bar.y)));x.restore()}}],options:{responsive:false,indexAxis:'y',animation:false,layout:{padding:{right:110}},plugins:{legend:{display:false},tooltip:{enabled:false}},scales:{x:{beginAtZero:true,title:{display:true,text:lang==='zh'?'查询耗时（毫秒） · 越短越好':'Query latency (ms) · lower is better',color:muted,font:{size:18}},ticks:{color:muted,font:{size:20}},grid:{color:line},border:{display:false}},y:{ticks:{color:ink,font:{size:22}},grid:{display:false},border:{display:false}}}}});
  ctx.drawImage(plot,60,280);ctx.strokeStyle=line;ctx.beginPath();ctx.moveTo(60,1080);ctx.lineTo(1740,1080);ctx.stroke();
  engines.forEach((e,j)=>{ctx.fillStyle=ink;ctx.font='500 20px system-ui';ctx.fillText(names[j],640+j*280,1108)});
  const rows=[['bulk_append_64',lang==='zh'?'直接追加 64（条/秒）↑':'Direct append 64 (rows/s) ↑'],['bulk_shuffled_16384',lang==='zh'?'乱序批写 16384（条/秒）↑':'Shuffled 16384 (rows/s) ↑'],['storage_before',lang==='zh'?'有效数据与索引（MiB）↓':'Active data and indexes (MiB) ↓'],['storage_all_parts',lang==='zh'?'含 CH 待清理旧块（MiB）↓':'Including inactive CH parts (MiB) ↓']];
  rows.forEach(([key,label],i)=>{const y=1152+i*48;ctx.font='20px system-ui';ctx.fillStyle=muted;ctx.fillText(label,60,y);engines.forEach((e,j)=>{const v=find(e,key).median/(key.startsWith('storage')?1048576:1);ctx.fillStyle=ink;ctx.font='500 20px system-ui';ctx.fillText(new Intl.NumberFormat('en-US',{maximumFractionDigits:0}).format(v),640+j*280,y)})});
  ctx.fillStyle=muted;ctx.font='17px system-ui';
  const footer=lang==='zh'?[
   'SQLite 3.54.1 · DuckDB 2.0.0 · ClickHouse 26.10.2.103 · PostgreSQL 18.6 · 2026.11.11',
   'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3 · 读取预热后 5 次，直接批写 3 次。',
   'SQLite 缓存 4 MiB/连接；DuckDB 内存上限 4 GiB；CH 查询上限 4 GiB / mark cache 128 MiB；PG shared_buffers 128 MiB / work_mem 4 MiB。',
   '非等资源或同持久性测试。写入为预分配编号的直接批写，不含逐事件查找；Appender 转换 / CH 编码不计时，SQLite/PG 拼装计时。',
   'ClickHouse 沿用今天较早的已核对批次；同输入 SHA-256、同完整报告校验值。空间排除二进制、WAL 与固定服务开销。',
   '当前商业版为 PG + ClickHouse；DuckDB 仅为独立实验。单机暖缓存与有限写入突发不能代表生产 VPS 容量。'
  ]:[
   'SQLite 3.54.1 · DuckDB 2.0.0 · ClickHouse 26.10.2.103 · PostgreSQL 18.6 · 2026.11.11',
   'Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3 · Reads: 1 warmup + 5 samples; direct writes: 3 samples.',
   'SQLite cache 4 MiB/conn; DuckDB cap 4 GiB; CH query cap 4 GiB / mark cache 128 MiB; PG shared_buffers 128 MiB / work_mem 4 MiB.',
   'Budgets and durability differ. Writes use preassigned IDs without lookups; Appender/CH conversion excluded; SQLite/PG packing included.',
   'CH reuses an earlier verified run today: identical input SHA-256 and complete report hashes. Storage excludes binaries, WAL and fixed overhead.',
   'Cloud edition currently uses PG + ClickHouse; DuckDB remains experimental. Warm finite desktop measurements are not production VPS capacity.'
  ];footer.forEach((x,i)=>ctx.fillText(x,60,1355+i*32));return canvas.toDataURL('image/png');
 },{data,lang,theme});
 await writeFile(path.join(dir,`plost-four-${theme}${lang==='en'?'-en':''}.png`),Buffer.from(url.split(',')[1],'base64'));
}
if(errors.length)throw Error(errors.join('\n'));
await writeFile(path.join(dir,'checks','verification.json'),JSON.stringify({browser:'Google Chrome',chartStatesChecked:checked,viewports:[360,768,1200],themes:['light','dark'],languages:['zh','en'],realControls:'passed',pngDownload:'passed',reducedMotion:'passed',horizontalOverflow:false,pageErrors:errors,checkedAt:'2026-11-11'},null,2));
await browser.close();process.stdout.write(JSON.stringify({checked,errors:errors.length,pngs:9}));
