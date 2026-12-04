// Uses installed Google Chrome only. No bundled Chromium or Safari.
import {writeFile,mkdir} from 'node:fs/promises';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const {chromium}=await import(process.env.PLOST_PLAYWRIGHT_MODULE||'playwright');
const dir=path.resolve(process.argv[2]);
const browser=await chromium.launch({channel:'chrome',headless:true});
const page=await browser.newPage({viewport:{width:1200,height:1000},deviceScaleFactor:1});
const errors=[];page.on('pageerror',e=>errors.push(String(e)));
await page.goto(pathToFileURL(path.join(dir,'index.html')).href);
await page.waitForFunction(()=>window.benchmarkReady===true);
let checked=0;
for(const lang of ['zh','en'])for(const theme of ['light','dark'])for(const size of [100000,1000000,3000000])for(const metric of ['overview_24h','overview_30d','bounce_duration_30d','pages_rank_30d','entry_pages_30d','trend_30d','ingest_rows_per_sec','ingest_full_sync_rows_per_sec','mixed_read_latency','mixed_write_rows_per_sec','load_rows_per_sec','table_and_indexes_bytes']){
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size,metric});
 const actual=await page.locator('#values tr').count();if(actual!==3)throw Error('Missing exact values');checked++;
}
// Exercise real controls, not only the rendering helper.
await page.locator('[data-size="1000000"]').click();
await page.selectOption('#metric','trend_30d');
if(!await page.locator('#chart-title').textContent().then(v=>v.includes('1,000,000')))throw Error('Size interaction failed');
await page.locator('#language').click();await page.locator('#theme').click();
await page.waitForTimeout(750);
await mkdir(path.join(dir,'checks'),{recursive:true});
for(const width of [1200,360])for(const theme of ['light','dark']){
 await page.setViewportSize({width,height:1000});
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang:'zh',theme,size:3000000,metric:'overview_30d'});
 await page.waitForTimeout(100);
 const overflow=await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1);
 if(overflow)throw Error('Horizontal overflow at '+width);
 await page.screenshot({path:path.join(dir,'checks',`viewer-${width}-${theme}.png`),fullPage:true});
}
// Export the current chart using the viewer's real download interaction.
await page.setViewportSize({width:1200,height:1000});
await page.evaluate(()=>window.setBenchmarkView({lang:'zh',theme:'light',size:3000000,metric:'overview_30d'}));
const downloadPromise=page.waitForEvent('download');await page.locator('#download').click();
const download=await downloadPromise;await download.saveAs(path.join(dir,'plost-query-detail.png'));
// Share image: six read families plus ingestion/storage, from the same observed records.
for(const lang of ['zh','en'])for(const theme of ['light','dark']){
 const png=await page.evaluate(({lang,theme})=>{
  window.setBenchmarkView({lang,theme,size:3000000,metric:'overview_30d'});
  const data=JSON.parse(document.getElementById('benchmark-data').textContent),records=data.records,colors=theme==='dark'?['#bc9bff','#69baf0','#eab46b']:['#7652d6','#287db4','#b16d15'],ink=theme==='dark'?'#f1f1f3':'#202024',muted=theme==='dark'?'#b3b3bc':'#60606b',paper=theme==='dark'?'#181818':'#ffffff',line=theme==='dark'?'#3a3a40':'#e4e4e7';
  const engines=['sqlite','postgres','mysql'],names=['SQLite','PostgreSQL','MySQL'];
  const metrics=['overview_24h','overview_30d','bounce_duration_30d','pages_rank_30d','entry_pages_30d','trend_30d'];
  const labels=lang==='zh'?['24 小时汇总','30 天汇总','跳出率与时长','页面访客榜','入口页面','访问趋势']:['24h overview','30d overview','Bounce / duration','Page visitors','Entry pages','Trend'];
  const get=(e,m)=>records.find(r=>r.engine===e&&r.rows===3000000&&r.metric===m).median;
  const fmt=n=>new Intl.NumberFormat('en-US',{maximumFractionDigits:0}).format(n);
  const graph=document.createElement('canvas');graph.width=1680;graph.height=720;
  const chart=new Chart(graph,{type:'bar',data:{labels,datasets:engines.map((e,i)=>({label:names[i],data:metrics.map(m=>get(e,m)),backgroundColor:colors[i],borderWidth:0,borderRadius:3,maxBarThickness:24}))},plugins:[{id:'labels',afterDatasetsDraw(c){const x=c.ctx;x.save();x.font='22px system-ui';x.textBaseline='middle';x.fillStyle=ink;c.data.datasets.forEach((ds,i)=>c.getDatasetMeta(i).data.forEach((bar,j)=>{x.fillText(ds.data[j]===null?(lang==='zh'?'超时（见记录）':'Timeout; see record'):fmt(ds.data[j]),ds.data[j]===null?c.chartArea.left+8:bar.x+8,bar.y)}));x.restore()}}],options:{responsive:false,animation:false,devicePixelRatio:1,indexAxis:'y',layout:{padding:{right:96}},plugins:{legend:{display:false},tooltip:{enabled:false}},scales:{x:{beginAtZero:true,grid:{color:line},border:{display:false},ticks:{color:muted,font:{size:22},maxTicksLimit:6},title:{display:true,text:lang==='zh'?'查询耗时（毫秒） · 越短越好':'Query latency (ms) · Lower is better',color:muted,font:{size:18}}},y:{grid:{display:false},border:{display:false},ticks:{color:ink,font:{size:24}}}}}});
  const c=document.createElement('canvas');c.width=1800;c.height=1360;const x=c.getContext('2d');x.fillStyle=paper;x.fillRect(0,0,1800,1360);x.fillStyle=ink;x.font='600 26px system-ui';x.fillText('Plost / Database benchmarks',60,60);x.font='600 44px system-ui';x.fillText(lang==='zh'?'300 万条历史事件，逐项比较。':'3 million historical events. Compare each workload.',60,136);x.fillStyle=muted;x.font='22px system-ui';x.fillText(lang==='zh'?'30 天乱序合成数据 · 主站参与统计的浏览事件为 180 万条':'30 days of shuffled synthetic events · 1.8m pageviews on the primary site',60,184);
  names.forEach((name,i)=>{x.fillStyle=colors[i];x.fillRect(60+i*260,222,12,12);x.fillStyle=ink;x.font='24px system-ui';x.fillText(name,84+i*260,238)});
  x.drawImage(graph,60,272,1680,720);
  x.fillStyle=line;x.fillRect(60,1008,1680,1);
  const title=lang==='zh'?['采集写入（条/秒） ↑','事件表与索引（MiB） ↓']:['Ingestion (events/s) ↑','Event table + indexes (MiB) ↓'];
  for(let row=0;row<2;row++){const y=1052+row*48;x.fillStyle=muted;x.font='20px system-ui';x.fillText(title[row],60,y);engines.forEach((e,i)=>{x.fillStyle=ink;x.font='500 22px system-ui';const value=row===0?get(e,'ingest_rows_per_sec'):get(e,'table_and_indexes_bytes')/1048576;x.fillText(`${names[i]}  ${fmt(value)}`,640+i*360,y)})}
  x.fillStyle=muted;x.font='18px system-ui';x.fillText(data.versions.map(v=>`${v.engine==='postgres'?'PostgreSQL':v.engine==='sqlite'?'SQLite':'MySQL'} ${v.engine==='postgres'?(v.version.match(/PostgreSQL ([0-9.]+)/)||[])[1]:v.version}`).join(' · '),60,1144);x.fillText('Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3 · 2026.11.10',60,1176);
  x.fillText(lang==='zh'?'SQLite WAL/NORMAL · PostgreSQL 同步提交 · MySQL InnoDB 同步提交，binlog 关闭':'SQLite WAL/NORMAL · PostgreSQL synchronous commits · MySQL durable InnoDB commits, binlog off',60,1208);
  x.fillText(lang==='zh'?'读取：预热后 5 次中位数。写入：单次 2048 条突发。缓存：SQLite 4 MiB/连接，PG / MySQL 128 MiB。':'Reads: median of 5 warm samples. Writes: one 2,048-event burst. Cache: SQLite 4 MiB/conn; PG / MySQL 128 MiB.',60,1240);
  x.fillText(lang==='zh'?'MySQL 仅 SQL 实验，尚非产品选项。存储为事件表及索引，MySQL 为估计值。此图不代表生产容量。':'MySQL is SQL-only, not a product option. Storage includes event table + indexes; MySQL is estimated. Not a capacity guarantee.',60,1272);
  if(data.failures?.length){x.fillText(lang==='zh'?'MySQL 入口查询超过 180 秒限制；空位标注超时，非 0。失败与复测记录保留，不能据此认定普遍性能。':'MySQL entry-page queries exceeded 180s. Labeled gaps are timeouts, not zero. Failures/retries are retained, not a universal verdict.',60,1304)}
  const url=c.toDataURL('image/png');chart.destroy();return url;
 },{lang,theme});
 const filename=`plost-benchmark-${theme}${lang==='en'?'-en':''}.png`;
 await writeFile(path.join(dir,filename),Buffer.from(png.split(',')[1],'base64'));
}
// Reduced motion must disable animated updates.
await page.emulateMedia({reducedMotion:'reduce'});
await page.evaluate(()=>window.setBenchmarkView({metric:'trend_30d',animate:true}));
if(await page.evaluate(()=>Chart.getChart(document.getElementById('chart')).options.animation.duration)!==0)throw Error('Reduced motion is not respected');
if(errors.length)throw Error(errors.join('\n'));
await writeFile(path.join(dir,'checks','verification.json'),JSON.stringify({browser:'Google Chrome',chartStatesChecked:checked,viewports:[360,1200],themes:['light','dark'],realControls:'passed',pngDownload:'passed',horizontalOverflow:false,pageErrors:errors,checkedAt:'2026-11-10'},null,2));
await browser.close();
console.log(JSON.stringify({chartStatesChecked:checked,pngExports:5,errors}));
