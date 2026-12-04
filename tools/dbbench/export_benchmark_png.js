$('download').onclick=()=>{
 chart.stop();chart.update('none');
 const c=document.createElement('canvas');c.width=1600;c.height=1160;
 const ctx=c.getContext('2d');ctx.fillStyle=css('--paper');ctx.fillRect(0,0,c.width,c.height);
 ctx.fillStyle=css('--ink');ctx.font='600 32px system-ui';ctx.fillText('Plost / '+$('chart-title').textContent,48,64);
 ctx.font='20px system-ui';ctx.fillStyle=css('--muted');ctx.fillText($('direction').textContent,48,104);
 ctx.drawImage($('chart'),48,136,1504,560);
 ctx.font='18px system-ui';ctx.fillText($('versions').textContent,48,724);ctx.fillText($('foot-machine').textContent,48,764);
 const four=data.versions.some(v=>v.engine==='clickhouse'),zh=lang==='zh';
 const notes=[];
 if(metric==='summary_buffer_peak'){
  notes.push(zh?'单独未计时诊断执行的引擎缓冲区峰值，不是进程 RSS 或应用总内存；SQLite 无对应测量，空位不代表零。':'Separate untimed diagnostic: peak engine buffer memory, not process RSS or total application memory. SQLite has no equivalent measurement; missing is not zero.');
 }else if(metric==='mixed_summary_30d'){
  notes.push(zh?'一次有限混合实验：1 个读线程连续 4 次完整 30 天查询，与 8192 条、每批 256 条写入重叠；显示四次读的中位数。':'One finite mixed experiment: one reader runs four complete 30d queries overlapping 8192 writes in batches of 256. Shown value is the four-read median.');
 }else if(metric==='session_lookup'){
  notes.push(zh?'单线程查找：32 个已存在访客条件重复 5 组，每组算每次查询平均耗时，再取组中位数；不是独立请求 p50/p95。':'Single-thread lookup: 32 existing-visitor conditions in each of five groups. Median of per-group mean/query latencies, not individual-request p50/p95.');
 }else if(metric==='app_ingest_64'){
  notes.push(zh?'3 次有限样本，每次 512 条、每批 64 提交；每条含访问查找及准备好的 INSERT，不含生成、HTTP 或 GeoIP。':'Three finite 512-event samples, 64 per commit. Each event performs a session lookup and prepared INSERT. Generation, HTTP and GeoIP are excluded.');
 }else if(metric.startsWith('bulk_')){
  const count=metric.endsWith('_16384')?32768:8192;
  notes.push(zh?`3 次有限样本，每次 ${count} 条；编号预分配的直接批写，不含逐事件访问查找，不是完整应用采集吞吐。`:`Three finite ${count}-event samples: direct writes with preassigned IDs, excluding per-event session lookup. Not complete application-ingestion throughput.`);
  notes.push(zh?'DuckDB Appender 值转换与 ClickHouse JSON 编码在计时外；SQLite/PostgreSQL 参数与 SQL 拼装仍在计时内，各客户端路径不同。':'DuckDB Appender conversion and ClickHouse JSON encoding are outside timing; SQLite/PostgreSQL parameter and SQL packing remain timed. Client paths differ.');
 }else if(metric.startsWith('storage_')){
  notes.push(zh?'相同初始行数的数据与索引：SQLite/DuckDB 检查点后文件、PG relation 字节、CH parts；排除二进制、WAL、固定服务开销和峰值临时空间。':'Equal initial-row data and indexes: checkpointed SQLite/DuckDB files, PG relation bytes and CH parts. Excludes binaries, WAL, fixed service overhead and peak temporary files.');
  if(four)notes.push(zh?(metric==='storage_all_parts'?'CH 包含当时等待清理的失效 parts；其余引擎重复同次基准大小。':'CH 仅为有效压缩 parts，等待清理旧块会额外占盘；不是整个服务占用。'):(metric==='storage_all_parts'?'CH includes inactive parts awaiting cleanup at sampling; other engines repeat the same baseline bytes.':'CH shows active compressed parts only; inactive parts can occupy extra disk. Not total service storage.'));
 }else{
  notes.push(zh?'精确报告结果一致；直接 SQL 预热 1 次后计时 5 次，取中位数，绕过应用缓存，不是页面加载时延。':'Exact report outputs match. Direct SQL: one warmup and five timed samples, median shown. Application caches are bypassed; this is not page-load latency.');
 }
 notes.push(four?(zh?'SQLite 缓存 4 MiB/连接；DuckDB 内存上限 4 GiB、查询最多 6 线程；CH 查询上限 4 GiB、mark cache 128 MiB、最多 6 线程；PG shared_buffers 128 MiB / work_mem 4 MiB，自动并行，每个 gather 最多 6 workers。':'SQLite cache 4 MiB/conn; DuckDB cap 4 GiB, up to 6 query threads; CH query cap 4 GiB, mark cache 128 MiB, up to 6 threads; PG shared_buffers 128 MiB / work_mem 4 MiB, automatic parallelism, up to 6 workers per gather.'):(zh?'SQLite 缓存 4 MiB/连接；DuckDB 内存上限 4 GiB，查询线程上限 1/6；写入和空间只测一组，查找单独测单线程。':'SQLite cache 4 MiB/conn; DuckDB memory cap 4 GiB, query thread caps 1/6. Writes and storage are measured once; lookups use one thread.'));
 if(four)notes.push(zh?'ClickHouse 沿用今天较早完成的批次，已核对同一输入 SHA-256 和五类完整报告校验值；PostgreSQL 本轮重测完整五项汇总。':'ClickHouse reuses the earlier completed run today, verified by identical input SHA-256 and all five complete report hashes. PostgreSQL remeasures the complete five-field summary.');
 notes.push(zh?'资源和持久性保证不同，未做断电测试。64 GiB 桌面暖缓存与有限突发，不代表生产 VPS 持续容量；DuckDB 尚未接入当前 Go 后端。':'Resource budgets and durability differ; no power-loss test. Warm 64-GiB desktop and finite bursts do not establish sustained VPS capacity. DuckDB is not integrated into the current Go backend.');
 ctx.font='16px system-ui';let y=810;
 for(const note of notes){
  const tokens=zh?Array.from(note):note.split(/(\s+)/);let line='';
  for(const token of tokens){
   if(line&&ctx.measureText(line+token).width>1504){ctx.fillText(line.trimEnd(),48,y);y+=24;line=token.trimStart();}else line+=token;
  }
  if(line){ctx.fillText(line.trimEnd(),48,y);y+=24;}y+=8;
 }
 if(y>1144)throw Error('PNG methodology exceeds export height');
 const a=document.createElement('a');a.download=`plost-${metric}-${size}-${lang}.png`;a.href=c.toDataURL('image/png');a.click();
};
