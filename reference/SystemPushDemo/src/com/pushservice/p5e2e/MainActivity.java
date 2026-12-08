// SPDX-License-Identifier: Apache-2.0

package com.pushservice.p5e2e;

import android.Manifest;
import android.app.*;
import org.systempush.sdk.*;
import android.content.*;
import android.content.pm.PackageManager;
import android.os.*;
import android.util.AtomicFile;
import android.util.Log;
import android.view.*;
import android.widget.*;
import org.json.*;
import java.io.*;
import java.text.SimpleDateFormat;
import java.util.*;

/** Existing reference application, now an explicitly controlled public-API lab. */
public final class MainActivity extends Activity {
    private static final String TAG="SystemPushLab", CHANNEL="system_push_demo";
    private static final int MAX_STORE=1200000;
    private final Handler handler=new Handler(Looper.getMainLooper());
    private SystemPush.Client enrollmentClient;
    private LabState lab; private PushApi api; private AtomicFile store;
    private LinearLayout content; private String section="Status", selected;
    private boolean notificationsEnabled, includeIds=true, destroyed;
    private Object lastLogged; private String pendingExport;
    private final Runnable renderTask=()->render();
    private final Runnable saveTask=()->persist();

    @Override public void onCreate(Bundle state){
        super.onCreate(state);
        api=new PushApi();store=new AtomicFile(new File(getFilesDir(),"system-push-lab-history-v1.json"));
        lab=new LabState(api,(ms,task)->{handler.postDelayed(task,ms);return ()->handler.removeCallbacks(task);},System::currentTimeMillis,this::changed);
        restore();
        LinearLayout root=new LinearLayout(this);root.setOrientation(LinearLayout.VERTICAL);root.setPadding(12,10,12,6);
        TextView title=new TextView(this);title.setText("System Push Lab");title.setTextSize(20);root.addView(title);
        LinearLayout tabs=new LinearLayout(this);
        for(String name:new String[]{"Status","Inbox","Tests","Logs"}){Button b=new Button(this);b.setText(name);b.setTextSize(12);b.setOnClickListener(v->{section=name;render();});tabs.addView(b,new LinearLayout.LayoutParams(0,-2,1));}
        root.addView(tabs);ScrollView scroll=new ScrollView(this);content=new LinearLayout(this);content.setOrientation(LinearLayout.VERTICAL);scroll.addView(content);root.addView(scroll,new LinearLayout.LayoutParams(-1,0,1));setContentView(root);
        lab.lifecycle("CREATED_READ_ONLY");lab.refresh();render();
        // No registerInstallation/listener/ACK/permission request/provisioning on launch.
    }
    private void changed(){
        if(lab==null||destroyed)return;
        if(!lab.events.isEmpty()){
            Object e=lab.events.get(lab.events.size()-1);
            if(e!=lastLogged){lastLogged=e;Log.i(TAG,new JSONObject((Map<?,?>)e).toString());}
        }
        handler.removeCallbacks(renderTask);handler.post(renderTask);
        handler.removeCallbacks(saveTask);handler.postDelayed(saveTask,200);
    }
    private void text(String value){TextView t=new TextView(this);t.setText(value);t.setTextSize(14);t.setPadding(4,6,4,6);t.setTextIsSelectable(true);content.addView(t);}
    private Button button(String label,Runnable action){Button b=new Button(this);b.setText(label);b.setAllCaps(false);b.setOnClickListener(v->action.run());content.addView(b);return b;}
    private static String value(Object x){return x==null?"NOT VERIFIED":String.valueOf(x);}
    private static String time(long t){if(t==0)return "—";SimpleDateFormat f=new SimpleDateFormat("yyyy-MM-dd HH:mm:ss.SSS 'UTC'",Locale.ROOT);f.setTimeZone(TimeZone.getTimeZone("UTC"));return f.format(new Date(t));}
    private String appVersion(){try{android.content.pm.PackageInfo p=getPackageManager().getPackageInfo(getPackageName(),0);return p.versionName+" ("+p.getLongVersionCode()+")";}catch(Exception e){return "NOT VERIFIED";}}
    private boolean permission(String p){return checkSelfPermission(p)==PackageManager.PERMISSION_GRANTED;}
    private void render(){
        if(content==null||lab==null||destroyed)return;content.removeAllViews();
        if(section.equals("Status")){
            text("Diagnostic snapshot: "+time(System.currentTimeMillis())+"\nRead-only startup • no automatic registration");
            text(Build.MANUFACTURER+" "+Build.MODEL+" / "+Build.DEVICE+"\nAndroid "+Build.VERSION.RELEASE+" / SDK "+Build.VERSION.SDK_INT+"\nBuild "+Build.DISPLAY+"\nPatch "+Build.VERSION.SECURITY_PATCH+"\nFingerprint "+Build.FINGERPRINT);
            text("Package "+getPackageName()+"\nVersion "+appVersion()+"\nUSE_SYSTEM_PUSH: "+permission(Manifest.permission.USE_SYSTEM_PUSH)+"\nPOST_NOTIFICATIONS: "+permission(Manifest.permission.POST_NOTIFICATIONS));
            text("System Push: "+lab.apiStatus+"\nEffective API: "+value(lab.apiVersion)+"\nInstallation: "+(lab.installation==null?"NOT VERIFIED / no binding returned":lab.installation)+"\nListener registered by this instance: "+lab.listener+"\nApp ACK mode: "+lab.mode);
            text("Local enrollment journal: "+registrationStatus()+"\nLive server binding: NOT VERIFIED\nDevice ID / provisioning / key material / transport session: NOT EXPOSED by this public API\nApp journal is not the authoritative system inbox.");
            if(!lab.error.isEmpty())text("Last exception: "+lab.error);
            button("Refresh read-only status",lab::refresh);exportControls();
        }else if(section.equals("Inbox")){
            text("APP-LOCAL DIAGNOSTIC HISTORY\nNot the authoritative system inbox. Callback ≠ read ≠ App ACK. Pending identity may be NOT EXPOSED.\nObserved callback/pending IDs: "+lab.observedCount+" • reads: "+lab.readCount+" • App ACK success: "+lab.ackCount+" • callbacks: "+lab.callbackCount);
            button("Read next pending message (no ACK in Manual mode)",()->{LabState.Message m=lab.readPending();if(m!=null)selected=m.id;render();});
            if(lab.messages.isEmpty())text("No app-local message observations.");
            List<LabState.Message> messages=new ArrayList<>(lab.messages.values());Collections.reverse(messages);
            for(LabState.Message m:messages){button(m.id+"\n"+m.ack+" • reads "+m.reads+" • callbacks "+m.callbacks,()->{selected=m.id;render();});if(m.id.equals(selected)){text("Public message ID: "+(m.idExposed?m.id:"NOT EXPOSED — local pending-read record")+"\nPayload identity: "+m.payloadIdentity+"\nApp ACK basis: "+m.ackBasis+"\nInstallation: "+(m.installation==null?"NOT EXPOSED":m.installation)+"\nSequence: "+(m.sequence==0?"NOT EXPOSED":m.sequence)+"\nFirst observed: "+time(m.firstSeen)+"\nRead: "+time(m.readAt)+"\nApp ACK: "+time(m.ackAt)+"\nPayload (private local view, truncated to8192 chars):\n"+value(m.payload));if(m.idExposed)button("App ACK selected message",()->confirm("App ACK", "Acknowledge application handling of "+m.id+"? This does not control Device ACK. With a callback-only ID, payload association is NOT VERIFIED.",()->lab.ack(m.id)));}}
        }else if(section.equals("Tests")){
            text("Public application API only. Device ACK is owned by system transport.\nActive mode: "+lab.mode+" • listener: "+lab.listener+"\nEvery new Activity starts Manual; delayed tasks are not restored.");
            final EditText delay=new EditText(this);delay.setInputType(android.text.InputType.TYPE_CLASS_NUMBER);delay.setHint("Delay milliseconds1000..300000");delay.setText(String.valueOf(lab.delayMillis));content.addView(delay);
            button("Manual App ACK mode",()->lab.setMode("MANUAL",5000));
            button("Enable automatic read + App ACK",()->confirm("Automatic App ACK test mode","Future callbacks read pending, then App ACK an exposed pending ID or the callback ID. Current API may not expose payload identity: callback/payload association then remains NOT VERIFIED. Enable controlled test mode?",()->lab.setMode("AUTO",5000)));
            button("Enable delayed read + App ACK",()->{try{long ms=Long.parseLong(delay.getText().toString());confirm("Delayed App ACK test mode","Future callbacks read pending and schedule App ACK after "+ms+"ms. With callback-only IDs payload correlation is NOT VERIFIED. Closing/changing mode cancels delays.",()->lab.setMode("DELAYED",ms));}catch(Exception e){lab.failure("delayInput",e);}});
            button("Register listener",lab::registerListener);button("Unregister listener",lab::unregisterListener);
            button("Read pending now",()->{LabState.Message m=lab.readPending();if(m!=null)selected=m.id;});
            text("Product enrollment: API3 required. Configuration is public; backend session credential stays in memory and is never exported.");
            EditText configInput=new EditText(this);configInput.setHint("Paste public system-push.json");content.addView(configInput);
            EditText credential=new EditText(this);credential.setHint("Application backend user-session credential");credential.setInputType(129);credential.setSaveEnabled(false);content.addView(credential);
            button("Product register / reconcile",()->confirm("Product enrollment","Authorize device proof and app binding through your configured application backend? Existing keys are retained; unknown sequence state fails closed.",()->{
                try{if(enrollmentClient!=null){lab.failure("productEnrollment",new IllegalStateException("ENROLLMENT_IN_PROGRESS"));return;}Config config=Config.parse(configInput.getText().toString());SystemPush.Client client=SystemPush.initialize(this,config);enrollmentClient=client;String token=credential.getText().toString();credential.setText("");client.register(new HttpsGrantProvider(config,token)).whenComplete((id,error)->{client.close();handler.post(()->{if(enrollmentClient==client)enrollmentClient=null;if(destroyed)return;if(error!=null)lab.failure("productEnrollment",new IllegalStateException("ENROLLMENT_FAILED"));else{lab.event("API_RESULT","productEnrollment","REGISTERED",id,null);lab.refresh();}});});}catch(Exception e){if(enrollmentClient!=null){enrollmentClient.close();enrollmentClient=null;}lab.failure("productEnrollment",new IllegalStateException("CONFIG_OR_API_UNAVAILABLE"));}
            }));
            CheckBox notify=new CheckBox(this);notify.setText("Show reference notification on message read (payload hidden)");notify.setChecked(notificationsEnabled);notify.setOnCheckedChangeListener((v,on)->{notificationsEnabled=on;if(on){NotificationManager n=getSystemService(NotificationManager.class);n.createNotificationChannel(new NotificationChannel(CHANNEL,"System Push Lab",NotificationManager.IMPORTANCE_HIGH));if(!permission(Manifest.permission.POST_NOTIFICATIONS))requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS},1001);}lab.event("TEST_CONTROL","notification",on?"USER_ENABLED":"DISABLED",null,null);});content.addView(notify);
        }else{
            text("Structured local log • newest first • limit500 events\nBounded persistent app history; no server or system-inbox authority.");exportControls();
            for(int i=lab.events.size()-1;i>=0;i--){Map<String,Object> e=lab.events.get(i);text(time(LabState.num(e.get("timeMs")))+" "+e.get("type")+"\n"+e.get("method")+" → "+e.get("outcome")+(e.get("correlationId")==null?"":"\nID "+e.get("correlationId"))+(e.get("exceptionType")==null?"":"\n"+e.get("exceptionType")));}
        }
    }
    private String registrationStatus(){try{return api.get().registrationState();}catch(Exception e){return "NOT EXPOSED / API3 REQUIRED";}}
    private void confirm(String title,String message,Runnable action){new AlertDialog.Builder(this).setTitle(title).setMessage(message).setNegativeButton("Cancel",null).setPositiveButton("Confirm",(d,w)->action.run()).show();}
    private void exportControls(){
        CheckBox ids=new CheckBox(this);ids.setText("Include correlation IDs in export");ids.setChecked(includeIds);ids.setOnCheckedChangeListener((v,on)->includeIds=on);content.addView(ids);
        text("Export excludes all payloads and exception messages; no credentials, tokens or key material are collected.");
        button("Copy safe diagnostic JSON",()->{((ClipboardManager)getSystemService(CLIPBOARD_SERVICE)).setPrimaryClip(ClipData.newPlainText("System Push Lab diagnostics",exportJson()));Toast.makeText(this,"Safe JSON copied",Toast.LENGTH_SHORT).show();});
        button("Export safe JSON…",()->{Intent i=new Intent(Intent.ACTION_SEND);i.setType("application/json");i.putExtra(Intent.EXTRA_TEXT,exportJson());startActivity(Intent.createChooser(i,"Export System Push Lab diagnostics"));});
        button("Save safe JSON file…",()->{pendingExport=exportJson();Intent i=new Intent(Intent.ACTION_CREATE_DOCUMENT);i.addCategory(Intent.CATEGORY_OPENABLE);i.setType("application/json");i.putExtra(Intent.EXTRA_TITLE,"system-push-lab-"+System.currentTimeMillis()+".json");startActivityForResult(i,2001);});
    }
    @Override protected void onActivityResult(int request,int result,Intent data){
        super.onActivityResult(request,result,data);
        if(request==2001){String json=pendingExport;pendingExport=null;if(result==RESULT_OK&&data!=null&&data.getData()!=null&&json!=null){try(OutputStream output=getContentResolver().openOutputStream(data.getData(),"wt")){if(output==null)throw new IOException("document stream unavailable");output.write(json.getBytes(java.nio.charset.StandardCharsets.UTF_8));Toast.makeText(this,"Safe JSON saved",Toast.LENGTH_SHORT).show();}catch(Exception e){lab.failure("export",e);}}}
    }
    private String exportJson(){Map<String,Object> data=lab.snapshot(includeIds,false);data.put("application",LabState.map("package",getPackageName(),"version",appVersion()));data.put("android",LabState.map("release",Build.VERSION.RELEASE,"sdk",Build.VERSION.SDK_INT,"build",Build.DISPLAY,"fingerprint",Build.FINGERPRINT));data.put("permissions",LabState.map("USE_SYSTEM_PUSH",permission(Manifest.permission.USE_SYSTEM_PUSH),"POST_NOTIFICATIONS",permission(Manifest.permission.POST_NOTIFICATIONS)));return new JSONObject(data).toString();}
    private final class PushApi implements LabState.Api {
        Provider provider;
        private Provider get(){if(provider==null)provider=SystemPush.inspect(MainActivity.this);return provider;}
        public int version(){return get().apiVersion();}
        public String installation(){return get().installationId();}
        public void register(String id){throw new UnsupportedOperationException("Use product enrollment; raw installation IDs are not authority");}
        public void listen(LabState.Callback callback){get().setListener(getMainExecutor(),callback::message);}
        public void unlisten(){get().setListener(getMainExecutor(),null);}
        public LabState.Message pending() throws Exception {
            String payload=get().pendingMessage();if(payload==null)return null;
            // Payload JSON never supplies authoritative system identity.
            LabState.Message result=new LabState.Message(null,null,0,payload);
            if(notificationsEnabled&&permission(Manifest.permission.POST_NOTIFICATIONS)){try{getSystemService(NotificationManager.class).notify(1,new Notification.Builder(MainActivity.this,CHANNEL).setSmallIcon(android.R.drawable.stat_notify_chat).setContentTitle("System Push Lab pending message read").setContentText("Payload hidden; pending message identity NOT EXPOSED").setAutoCancel(true).build());}catch(Exception e){lab.failure("referenceNotification",e);}}
            return result;
        }
        public void ack(String id){get().acknowledgeApplicationMessage(id);}
    }
    private void persist(){
        if(lab==null)return;FileOutputStream output=null;
        try{
            byte[] bytes=new JSONObject(lab.snapshot(true,true)).toString().getBytes(java.nio.charset.StandardCharsets.UTF_8);
            while(bytes.length>MAX_STORE&&(!lab.messages.isEmpty()||!lab.events.isEmpty())){if(!lab.messages.isEmpty())lab.messages.remove(lab.messages.keySet().iterator().next());else lab.events.remove(0);bytes=new JSONObject(lab.snapshot(true,true)).toString().getBytes(java.nio.charset.StandardCharsets.UTF_8);}
            output=store.startWrite();output.write(bytes);store.finishWrite(output);
        }catch(Exception e){if(output!=null)store.failWrite(output);Log.e(TAG,"Diagnostic history persistence failed: "+e.getClass().getSimpleName());}
    }
    @SuppressWarnings("unchecked") private void restore(){
        try(FileInputStream input=store.openRead();ByteArrayOutputStream bytes=new ByteArrayOutputStream()){
            byte[] b=new byte[4096];int n;while((n=input.read(b))!=-1){if(bytes.size()+n>MAX_STORE)throw new IOException("history size limit");bytes.write(b,0,n);}
            lab.restore((Map<String,Object>)plain(new JSONObject(bytes.toString("UTF-8"))));
        }catch(FileNotFoundException absent){}catch(Exception error){Log.e(TAG,"Diagnostic history not loaded: "+error.getClass().getSimpleName());}
    }
    private static Object plain(Object value) throws JSONException {
        if(value==JSONObject.NULL)return null;
        if(value instanceof JSONObject){Map<String,Object> m=new LinkedHashMap<>();Iterator<String> keys=((JSONObject)value).keys();while(keys.hasNext()){String k=keys.next();m.put(k,plain(((JSONObject)value).get(k)));}return m;}
        if(value instanceof JSONArray){List<Object> list=new ArrayList<>();for(int i=0;i<((JSONArray)value).length();i++)list.add(plain(((JSONArray)value).get(i)));return list;}
        return value;
    }
    @Override protected void onStart(){super.onStart();if(lab!=null)lab.lifecycle("STARTED");}
    @Override protected void onResume(){super.onResume();if(lab!=null)lab.lifecycle("RESUMED");}
    @Override protected void onPause(){if(lab!=null)lab.lifecycle("PAUSED");super.onPause();}
    @Override protected void onStop(){if(lab!=null){lab.lifecycle("STOPPED");handler.removeCallbacks(saveTask);persist();}super.onStop();}
    @Override protected void onDestroy(){if(enrollmentClient!=null){enrollmentClient.close();enrollmentClient=null;}if(lab!=null){lab.close();handler.removeCallbacks(saveTask);persist();}destroyed=true;handler.removeCallbacks(renderTask);super.onDestroy();}
}
