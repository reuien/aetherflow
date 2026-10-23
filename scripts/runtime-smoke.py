#!/usr/bin/env python3
# Process-level verification using only a disposable local PostgreSQL cluster and fake provider.
import json, os, signal, socket, subprocess, threading, time, urllib.request, urllib.error
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
from pathlib import Path
import sys
root=Path(sys.argv[1]).resolve()
# This script is invoked only with a fresh cluster owned by verify-local.sh.
if not (root/'data'/'PG_VERSION').exists():raise SystemExit('Expected disposable verification cluster')
gate=threading.Event();hold=threading.Event()
class Provider(BaseHTTPRequestHandler):
 def log_message(self,*args):pass
 def do_POST(self):
  payload=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
  self.send_response(200);self.send_header('Content-Type','text/event-stream');self.end_headers()
  try:
   self.wfile.write(b'data: {"choices":[{"delta":{"content":"hello "}}]}\n\n');self.wfile.flush()
   (hold if 'hold' in payload['messages'][-1]['content'] else gate).wait(20)
   self.wfile.write(b'data: {"choices":[{"delta":{"content":"world"}}],"usage":{"prompt_tokens":7,"completion_tokens":2}}\n\ndata: [DONE]\n\n');self.wfile.flush()
  except (BrokenPipeError,ConnectionResetError):pass
provider=ThreadingHTTPServer(('127.0.0.1',0),Provider);provider.daemon_threads=True
threading.Thread(target=provider.serve_forever,daemon=True).start()
sock=socket.socket();sock.bind(('127.0.0.1',0));port=sock.getsockname()[1];sock.close()
config=root/'smoke.local.yaml';config.write_text(f'address: 0.0.0.0:{port}\ndeepseek_api_key: fake-local-test-key\ndeepseek_endpoint: http://127.0.0.1:{provider.server_port}/\ndatabase_url: postgresql://aetherflow_test@/aetherflow_smoke?host={root}&port=5432\n');config.chmod(0o600)
env=os.environ.copy();env['AETHERFLOW_CONFIG']=str(config)
# Explicit smoke config overrides any ambient external provider/database settings.
for key in list(env):
 if (key.startswith('AETHERFLOW_') and key!='AETHERFLOW_CONFIG') or key.startswith('DEEPSEEK_'):env.pop(key)
log=open(root/'smoke.log','w');app=subprocess.Popen([str(root/'aetherflow')],env=env,stdout=log,stderr=log)
base=f'http://127.0.0.1:{port}'
def call(path,body=None,key=None):
 headers={'Content-Type':'application/json'}
 if key:headers['Idempotency-Key']=key
 req=urllib.request.Request(base+path,data=json.dumps(body).encode() if body is not None else None,headers=headers)
 try:
  with urllib.request.urlopen(req,timeout=5) as r:return r.status,json.load(r)
 except urllib.error.HTTPError as e:return e.code,json.load(e)
def wait_ready():
 for _ in range(100):
  try:
   if call('/readyz')[0]==200:return
  except OSError:pass
  time.sleep(.05)
 raise AssertionError('service not ready')
def submit(prompt,key):
 status,body=call('/v1/runs',{'workflow':{'name':'smoke','nodes':[{'id':'answer','type':'llm','prompt':prompt}]}},key);assert status==202,(status,body);return body['run']['id']
try:
 wait_ready();assert call('/v1/status')[1]['max_concurrent']==16
 run=submit('normal','normal')
 stream=urllib.request.urlopen(base+f'/v1/runs/{run}/events',timeout=5)
 assert stream.readline()==b'event: snapshot\n';gate.set()
 data=stream.read().decode();stream.close()
 assert 'event: text_delta' in data and 'event: NODE_SUCCEEDED' in data and 'event: run_terminal' in data,data
 record=call('/v1/runs/'+run)[1];assert record['status']=='SUCCESS' and record['outputs']['answer']=='hello world' and record['usage']['input_tokens']==7,record
 print('PASS: real process submit -> provider stream -> SSE -> durable result and usage',flush=True)
 subprocess.run(['pg_ctl','-D',str(root/'data'),'-m','fast','-w','stop'],check=True,stdout=subprocess.DEVNULL)
 assert call('/readyz')[0]==503;assert call('/healthz')[0]==200
 print('PASS: database outage readiness=503, liveness=200',flush=True)
 subprocess.run(['pg_ctl','-D',str(root/'data'),'-l',str(root/'server.log'),'-o',f"-h '' -p 5432 -k '{root}'",'-w','start'],check=True,stdout=subprocess.DEVNULL)
 wait_ready();assert call('/v1/runs/'+run)[1]['outputs']['answer']=='hello world'
 print('PASS: database restart reconnect and retained result',flush=True)
 active=submit('hold','hold')
 active_stream=urllib.request.urlopen(base+f'/v1/runs/{active}/events',timeout=5);assert active_stream.readline()==b'event: snapshot\n'
 app.send_signal(signal.SIGTERM);app.wait(timeout=12);assert app.returncode==0,app.returncode
 active_stream.read();active_stream.close()
 result=subprocess.check_output(['psql','-h',str(root),'-p','5432','-U','aetherflow_test','-d','aetherflow_smoke','-Atc',f"select status from workflow_runs where id='{active}'"],text=True).strip();assert result=='CANCELLED',result
 print('PASS: shutdown exits, closes SSE and durably cancels active run',flush=True)
 # Start again and ensure persisted successful result remains available.
 app=subprocess.Popen([str(root/'aetherflow')],env=env,stdout=log,stderr=log);wait_ready();assert call('/v1/runs/'+run)[1]['status']=='SUCCESS'
 print('PASS: process restart retrieves durable successful result',flush=True)
finally:
 gate.set();hold.set()
 if app.poll() is None:
  app.send_signal(signal.SIGTERM)
  try:app.wait(timeout=12)
  except subprocess.TimeoutExpired:app.kill();app.wait()
 provider.shutdown();provider.server_close();log.close()
