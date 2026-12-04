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
for(const lang of ['zh','en'])for(const theme of ['light','dark'])for(const size of [100000,1000000,3000000])for(const metric of ['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d','ingest','mixed_read','mixed_ingest','bulk_ingest','storage_before','storage_after']){
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size,metric});
 const actual=await page.locator('#values tr').count();if(actual!==4)throw Error('Missing exact values');checked++;
}
// Exercise real controls, not only the rendering helper.
await page.locator('[data-size="1000000"]').click();
await page.selectOption('#metric','trend_30d');
if(!await page.locator('#chart-title').textContent().then(v=>v.includes('1,000,000')))throw Error('Size interaction failed');
await page.locator('#language').click();await page.locator('#theme').click();
await page.waitForTimeout(750);
await mkdir(path.join(dir,'checks'),{recursive:true});
for(const width of [1200,360])for(const theme of ['light','dark'])for(const lang of ['zh','en']){
 await page.setViewportSize({width,height:1000});
 await page.evaluate(opts=>window.setBenchmarkView(opts),{lang,theme,size:3000000,metric:'summary_30d'});
 await page.waitForTimeout(100);
 const overflow=await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth+1);
 if(overflow)throw Error('Horizontal overflow at '+width);
 await page.screenshot({path:path.join(dir,'checks',`viewer-${width}-${theme}${lang==='en'?'-en':''}.png`),fullPage:true});
}
// Export the current chart using the viewer's real download interaction.
await page.setViewportSize({width:1200,height:1000});
await page.evaluate(()=>window.setBenchmarkView({lang:'zh',theme:'light',size:3000000,metric:'summary_30d'}));
const downloadPromise=page.waitForEvent('download');await page.locator('#download').click();
const download=await downloadPromise;await download.saveAs(path.join(dir,'plost-sqlite-query-detail.png'));
// Share image: six read families plus ingestion/storage, from the same observed records.
for(const lang of ['zh','en'])for(const theme of ['light','dark']){
 const png=await page.evaluate(({lang,theme})=>{
  window.setBenchmarkView({lang,theme,size:3000000,metric:'summary_30d'});
  const data=JSON.parse(document.getElementById('benchmark-data').textContent),records=data.records,colors=theme==='dark'?['#bc9bff','#69baf0','#eab46b','#76c9a8']:['#7652d6','#287db4','#b16d15','#238367'],ink=theme==='dark'?'#f1f1f3':'#202024',muted=theme==='dark'?'#b3b3bc':'#60606b',paper=theme==='dark'?'#181818':'#ffffff',line=theme==='dark'?'#3a3a40':'#e4e4e7';
  const engines=['baseline','sql_only','sql_narrow','sql_wide'],names=lang==='zh'?['原始查询','只改查询','SQL＋窄索引','SQL＋宽索引']:['Baseline','SQL only','Compact index','Wide index'];
  const metrics=['summary_1d','summary_30d','page_visitors_30d','entry_pages_30d','trend_30d'];
  const labels=lang==='zh'?['完整 24 小时汇总','完整 30 天汇总','页面访客榜','入口页面','访问趋势']:['Complete 24h summary','Complete 30d summary','Page visitors','Entry pages','Trend'];
  const get=(e,m)=>records.find(r=>r.engine===e&&r.rows===3000000&&r.metric===m).median;
  const fmt=n=>new Intl.NumberFormat('en-US',{maximumFractionDigits:0}).format(n);
  const graph=document.createElement('canvas');graph.width=1680;graph.height=720;
  const chart=new Chart(graph,{type:'bar',data:{labels,datasets:engines.map((e,i)=>({label:names[i],data:metrics.map(m=>get(e,m)),backgroundColor:colors[i],borderWidth:0,borderRadius:3,maxBarThickness:24}))},plugins:[{id:'labels',afterDatasetsDraw(c){const x=c.ctx;x.save();x.font='22px system-ui';x.textBaseline='middle';x.fillStyle=ink;c.data.datasets.forEach((ds,i)=>c.getDatasetMeta(i).data.forEach((bar,j)=>{x.fillText(ds.data[j]===null?(lang==='zh'?'超时（见记录）':'Timeout; see record'):fmt(ds.data[j]),ds.data[j]===null?c.chartArea.left+8:bar.x+8,bar.y)}));x.restore()}}],options:{responsive:false,animation:false,devicePixelRatio:1,indexAxis:'y',layout:{padding:{right:96}},plugins:{legend:{display:false},tooltip:{enabled:false}},scales:{x:{beginAtZero:true,grid:{color:line},border:{display:false},ticks:{color:muted,font:{size:22},maxTicksLimit:6},title:{display:true,text:lang==='zh'?'查询耗时（毫秒） · 越短越好':'Query latency (ms) · Lower is better',color:muted,font:{size:18}}},y:{grid:{display:false},border:{display:false},ticks:{color:ink,font:{size:24}}}}}});
  const c=document.createElement('canvas');c.width=1800;c.height=1408;const x=c.getContext('2d');x.fillStyle=paper;x.fillRect(0,0,1800,1408);x.fillStyle=ink;x.font='600 26px system-ui';x.fillText('Plost / SQLite optimization',60,60);x.font='600 44px system-ui';x.fillText(lang==='zh'?'300 万条历史事件，SQLite 优化复测。':'3 million historical events. SQLite query optimization.',60,136);x.fillStyle=muted;x.font='22px system-ui';x.fillText(lang==='zh'?'完整汇总包括访客、访问、浏览量、跳出率、时长 · 四种方案统计结果一致':'Complete summaries include all five metrics · Matching results across all four variants',60,184);
  names.forEach((name,i)=>{x.fillStyle=colors[i];x.fillRect(60+i*380,222,12,12);x.fillStyle=ink;x.font='24px system-ui';x.fillText(name,84+i*380,238)});
  x.drawImage(graph,60,272,1680,720);
  x.fillStyle=line;x.fillRect(60,1008,1680,1);
  const title=lang==='zh'?['追加采集（条/秒） ↑','乱序批量（条/秒） ↑','事件表与索引（MiB） ↓']:['Append ingestion (events/s) ↑','Shuffled bulk inserts (events/s) ↑','Event table + indexes (MiB) ↓'];
  for(let row=0;row<3;row++){const y=1052+row*48;x.fillStyle=muted;x.font='20px system-ui';x.fillText(title[row],60,y);engines.forEach((e,i)=>{x.fillStyle=ink;x.font='500 22px system-ui';const value=row===0?get(e,'ingest'):row===1?get(e,'bulk_ingest'):get(e,'storage_before')/1048576;x.fillText(`${names[i]}  ${fmt(value)}`,520+i*320,y)})}
  x.fillStyle=muted;x.font='18px system-ui';x.fillText(data.versions.map(v=>`${v.engine==='postgres'?'PostgreSQL':v.engine==='sqlite'?'SQLite':'MySQL'} ${v.engine==='postgres'?(v.version.match(/PostgreSQL ([0-9.]+)/)||[])[1]:v.version}`).join(' · '),60,1192);x.fillText('Apple M5 Max · 18 logical CPUs · 64 GiB RAM · macOS 27.3 · 2026.11.10',60,1224);
  x.fillText(lang==='zh'?'所有方案相同：SQLite WAL/NORMAL · 每连接 4 MiB 缓存 · 单写入连接，最多 6 个读连接':'Identical settings: SQLite WAL/NORMAL · 4 MiB per connection · One writer, up to six readers',60,1256);
  x.fillText(lang==='zh'?'读取：预热后 5 次中位数；追加采集：5 次；乱序批量：3 次。索引仅针对浏览事件。':'Reads: five warm samples. Append ingestion: five bursts. Shuffled bulk inserts: three bursts. Indexes cover pageviews only.',60,1288);
  x.fillText(lang==='zh'?'占用在相同行数、写入探针开始前测量。查询临时文件峰值未测；此图不代表生产容量。':'Storage is measured at identical row counts before write probes. Peak query work-file space and production capacity are not measured.',60,1320);
  if(data.failures?.length){x.fillText(lang==='zh'?'MySQL 入口查询超过 180 秒限制；空位标注超时，非 0。失败与复测记录保留，不能据此认定普遍性能。':'MySQL entry-page queries exceeded 180s. Labeled gaps are timeouts, not zero. Failures/retries are retained, not a universal verdict.',60,1352)}
  const url=c.toDataURL('image/png');chart.destroy();return url;
 },{lang,theme});
 const filename=`plost-sqlite-optimization-${theme}${lang==='en'?'-en':''}.png`;
 await writeFile(path.join(dir,filename),Buffer.from(png.split(',')[1],'base64'));
}
// Reduced motion must disable animated updates.
await page.emulateMedia({reducedMotion:'reduce'});
await page.evaluate(()=>window.setBenchmarkView({metric:'trend_30d',animate:true}));
if(await page.evaluate(()=>Chart.getChart(document.getElementById('chart')).options.animation.duration)!==0)throw Error('Reduced motion is not respected');
if(errors.length)throw Error(errors.join('\n'));
await writeFile(path.join(dir,'checks','verification.json'),JSON.stringify({browser:'Google Chrome',chartStatesChecked:checked,viewports:[360,1200],themes:['light','dark'],languages:['zh','en'],realControls:'passed',pngDownload:'passed',horizontalOverflow:false,pageErrors:errors,checkedAt:'2026-11-10'},null,2));
await browser.close();
console.log(JSON.stringify({chartStatesChecked:checked,pngExports:5,errors}));
