// SPDX-License-Identifier: Apache-2.0

package com.pushservice.p5e2e;

import java.util.*;

/** App-local diagnostics, never the authoritative system inbox. No Android dependencies. */
final class LabState {
    static final int MAX_EVENTS=500, MAX_MESSAGES=100, MAX_PAYLOAD=8192;
    interface Callback { void message(String id); }
    interface Api {
        int version() throws Exception;
        String installation() throws Exception;
        void register(String id) throws Exception;
        void listen(Callback callback) throws Exception;
        void unlisten() throws Exception;
        Message pending() throws Exception;
        void ack(String id) throws Exception;
    }
    interface Cancel { void cancel(); }
    interface Scheduler { Cancel later(long millis, Runnable task); }
    interface Clock { long now(); }
    static final class Message {
        String id, installation, payload; long sequence, firstSeen, readAt, ackAt;
        int callbacks, reads; long callbackReadOrdinal; boolean idExposed=true; String payloadIdentity="NOT_READ", ackBasis="NONE"; String ack="NOT_ACKED";
        Message(String id,String installation,long sequence,String payload) {
            this.id=cut(id,256);this.installation=cut(installation,256);this.sequence=sequence;
            this.payload=cut(payload,MAX_PAYLOAD);
        }
    }
    final Api api; final Scheduler scheduler; final Clock clock; final Runnable changed;
    final LinkedHashMap<String,Message> messages=new LinkedHashMap<>();
    final ArrayList<Map<String,Object>> events=new ArrayList<>();
    final HashMap<String,Cancel> delayed=new HashMap<>();
    String mode="MANUAL", installation, error="", apiStatus="NOT_VERIFIED";
    Integer apiVersion; boolean listener, installationObserved; long delayMillis=5000, observedCount, readCount, ackCount, callbackCount;
    boolean closed; String callbackContext; long lastUnattributedReadOrdinal;
    LabState(Api api,Scheduler scheduler,Clock clock,Runnable changed) {
        this.api=api;this.scheduler=scheduler;this.clock=clock;this.changed=changed;
        // Construction/restoration never calls the API or enables test modes.
    }
    static String cut(String s,int n){return s==null?null:s.substring(0,Math.min(s.length(),n));}
    static String safe(String s){
        if(s==null)return "";
        if(s.matches("(?is).*(secret|token|password|credential|private.?key|authorization|bearer).*"))return "[REDACTED]";
        return cut(s.replaceAll("((?:https?|wss?)://)[^/@\\s]+:[^/@\\s]+@","$1[REDACTED]@"),256);
    }
    static String exportId(String s){return s==null?null:(s.matches("(?:msg|ins|dev|ses)_[0-9a-f]{32}")?s:"NOT_EXPORTED_NONSTANDARD_ID");}
    static Map<String,Object> map(Object... pairs){Map<String,Object> m=new LinkedHashMap<>();for(int i=0;i<pairs.length;i+=2)m.put((String)pairs[i],pairs[i+1]);return m;}
    void event(String type,String method,String outcome,String id,String exception){
        events.add(map("timeMs",clock.now(),"type",type,"method",method,"outcome",outcome,"correlationId",exportId(id),"exceptionType",exception));
        while(events.size()>MAX_EVENTS)events.remove(0);
        changed.run();
    }
    void failure(String method,Throwable e){error=e.getClass().getSimpleName()+": "+safe(e.getMessage());event("EXCEPTION",method,"FAILED",null,e.getClass().getSimpleName());}
    void lifecycle(String name){event("LIFECYCLE",name,"OBSERVED",null,null);}
    void refresh(){
        event("API_CALL","getApiVersion","READ_ONLY",null,null);
        try{apiVersion=api.version();apiStatus="AVAILABLE";event("API_RESULT","getApiVersion",String.valueOf(apiVersion),null,null);}
        catch(Exception|LinkageError e){apiVersion=null;apiStatus="NOT_VERIFIED";failure("getApiVersion",e);}
        event("API_CALL","getInstallationId","READ_ONLY",null,null);
        try{installation=api.installation();installationObserved=true;event("API_RESULT","getInstallationId",installation==null?"NO_BINDING":"BOUND",installation,null);}
        catch(Exception|LinkageError e){installation=null;installationObserved=false;failure("getInstallationId",e);}
    }
    void register(String id){
        if(id==null||id.trim().isEmpty()||id.length()>256){failure("registerInstallation",new IllegalArgumentException("installation ID required (max256)"));return;}
        event("API_CALL","registerInstallation","EXPLICIT_USER_ACTION",id,null);
        try{api.register(id.trim());event("API_RESULT","registerInstallation","SUCCESS",id.trim(),null);refresh();}
        catch(Exception|LinkageError e){failure("registerInstallation",e);}
    }
    void registerListener(){
        if(listener)return;
        event("API_CALL","registerMessageListener","EXPLICIT_USER_ACTION",null,null);
        try{api.listen(this::callback);listener=true;event("API_RESULT","registerMessageListener","SUCCESS",null,null);}
        catch(Exception|LinkageError e){failure("registerMessageListener",e);}
    }
    void unregisterListener(){
        if(!listener)return;
        event("API_CALL","unregisterMessageListener","USER_OR_OWNED_LIFECYCLE_CLEANUP",null,null);
        try{api.unlisten();listener=false;event("API_RESULT","unregisterMessageListener","SUCCESS",null,null);}
        catch(Exception|LinkageError e){failure("unregisterMessageListener",e);}
    }
    Message ensure(String id){
        if(id==null||id.isEmpty()||id.length()>256)throw new IllegalArgumentException("message_id not exposed; cannot ACK safely");
        Message m=messages.get(id);
        if(m==null){m=new Message(id,null,0,null);m.firstSeen=clock.now();messages.put(id,m);observedCount++;}
        while(messages.size()>MAX_MESSAGES){String oldest=messages.keySet().iterator().next();Cancel c=delayed.remove(oldest);if(c!=null)c.cancel();messages.remove(oldest);}
        return m;
    }
    void callback(String id){
        if(closed)return;
        try{Message m=ensure(id);m.callbacks++;m.callbackReadOrdinal=readCount;callbackCount++;event("LISTENER_CALLBACK","onMessageAvailable","CALLBACK_ONLY",id,null);}
        catch(Exception e){failure("onMessageAvailable",e);return;}
        // Reading and App ACK are separate, only opt-in test modes perform them automatically.
        if(!mode.equals("MANUAL")){callbackContext=id;try{readPending();}finally{callbackContext=null;}}
    }
    Message readPending(){
        event("API_CALL","getPendingMessage","READ",null,null);
        try{
            Message value=api.pending();
            if(value==null){event("API_RESULT","getPendingMessage","EMPTY",null,null);return null;}
            boolean exposed=value.id!=null&&!value.id.isEmpty();
            Message m=ensure(exposed?value.id:"local-read-"+(readCount+1));if(!exposed){observedCount--;m.idExposed=false;}m.payloadIdentity=exposed?"PENDING_API_ID":"NOT_EXPOSED";m.installation=value.installation;m.sequence=value.sequence;m.payload=cut(value.payload,MAX_PAYLOAD);m.readAt=clock.now();m.reads++;readCount++;
            if(!exposed)lastUnattributedReadOrdinal=readCount;
            event("MESSAGE_READ","getPendingMessage",exposed?"SUCCESS":"IDENTITY_NOT_EXPOSED",exposed?m.id:null,null);
            String ackTarget=exposed?m.id:callbackContext;
            if(mode.equals("AUTO")&&ackTarget!=null)ack(ackTarget);
            else if(mode.equals("DELAYED")&&ackTarget!=null&&messages.containsKey(ackTarget)&&!messages.get(ackTarget).ack.equals("ACKED")&&!delayed.containsKey(ackTarget)){
                messages.get(ackTarget).ack="DELAY_PENDING";final String id=ackTarget;
                delayed.put(id,scheduler.later(delayMillis,()->{delayed.remove(id);if(!closed&&mode.equals("DELAYED"))ack(id);}));
                event("APP_ACK_SCHEDULED","acknowledgeMessage","DELAYED",id,null);
            }
            return m;
        }catch(Exception|LinkageError e){failure("getPendingMessage",e);return null;}
    }
    void ack(String id){
        Message m=messages.get(id);
        if(m==null||!m.idExposed||(m.reads==0&&!(m.callbacks>0&&lastUnattributedReadOrdinal>m.callbackReadOrdinal))){failure("acknowledgeMessage",new IllegalStateException("need an exposed pending ID, or known callback ID after a pending read; payload correlation may be NOT VERIFIED"));return;}
        if(m.ack.equals("ACKED")){event("APP_ACK","acknowledgeMessage","ALREADY_ACKED_LOCALLY",id,null);return;}
        Cancel c=delayed.remove(id);if(c!=null)c.cancel();
        event("API_CALL","acknowledgeMessage","APP_ACK_ONLY",id,null);
        try{api.ack(id);m.ackBasis=m.reads>0?"EXPOSED_PENDING_ID":"CALLBACK_ID_PAYLOAD_CORRELATION_NOT_VERIFIED";m.ack="ACKED";m.ackAt=clock.now();ackCount++;event("APP_ACK","acknowledgeMessage","SUCCESS",id,null);}
        catch(Exception|LinkageError e){m.ack="ACK_FAILED";failure("acknowledgeMessage",e);}
    }
    void setMode(String next,long millis){
        if(!Arrays.asList("MANUAL","AUTO","DELAYED").contains(next)||millis<1000||millis>300000){failure("testMode",new IllegalArgumentException("delay must be1000..300000ms"));return;}
        cancelDelayed();mode=next;delayMillis=millis;event("TEST_MODE","setMode",next,null,null);
        // Enabling a mode never reads/ACKs an existing message implicitly.
    }
    void cancelDelayed(){for(Cancel c:delayed.values())c.cancel();delayed.clear();for(Message m:messages.values())if(m.ack.equals("DELAY_PENDING"))m.ack="DELAY_CANCELLED";}
    void close(){cancelDelayed();unregisterListener();closed=true;lifecycle("DESTROYED");}
    Map<String,Object> snapshot(boolean ids,boolean privateHistory){
        List<Object> rows=new ArrayList<>();
        for(Message m:messages.values()){
            Map<String,Object> row=map("firstSeenMs",m.firstSeen,"readAtMs",m.readAt,"appAckAtMs",m.ackAt,"callbacks",m.callbacks,"reads",m.reads,"appAckState",m.ack,"messageIdExposed",m.idExposed,"payloadIdentity",m.payloadIdentity,"appAckBasis",m.ackBasis);
            if(ids){row.put("messageId",m.idExposed?(privateHistory?m.id:exportId(m.id)):null);if(!m.idExposed)row.put("localObservationId",m.id);row.put("installationId",privateHistory?m.installation:exportId(m.installation));row.put("sequence",m.sequence);}
            if(privateHistory)row.put("payload",m.payload);
            rows.add(row);
        }
        List<Object> log=new ArrayList<>();for(Map<String,Object> e:events){Map<String,Object> row=new LinkedHashMap<>(e);if(!ids)row.remove("correlationId");
            if(!privateHistory){
                row.put("correlationId",ids?exportId((String)e.get("correlationId")):null);
                String type=String.valueOf(e.get("type")),method=String.valueOf(e.get("method")),outcome=String.valueOf(e.get("outcome"));
                if(!Arrays.asList("LIFECYCLE","EXCEPTION","API_CALL","API_RESULT","LISTENER_CALLBACK","MESSAGE_READ","APP_ACK_SCHEDULED","APP_ACK","TEST_MODE","TEST_CONTROL").contains(type))row.put("type","NOT_EXPORTED");
                if(!Arrays.asList("getApiVersion","getInstallationId","registerInstallation","registerMessageListener","unregisterMessageListener","onMessageAvailable","getPendingMessage","acknowledgeMessage","testMode","setMode","notification","delayInput","referenceNotification","CREATED_READ_ONLY","STARTED","RESUMED","PAUSED","STOPPED","DESTROYED").contains(method))row.put("method","NOT_EXPORTED");
                if(!outcome.matches("[0-9]{1,5}")&&!Arrays.asList("READ_ONLY","BOUND","NO_BINDING","EXPLICIT_USER_ACTION","SUCCESS","FAILED","USER_OR_OWNED_LIFECYCLE_CLEANUP","CALLBACK_ONLY","READ","EMPTY","DELAYED","APP_ACK_ONLY","ALREADY_ACKED_LOCALLY","IDENTITY_NOT_EXPOSED","MANUAL","AUTO","USER_ENABLED","DISABLED","OBSERVED").contains(outcome))row.put("outcome","NOT_EXPORTED");
                Object error=e.get("exceptionType");row.put("exceptionType",error==null?null:safe(String.valueOf(error)));
            }
            log.add(row);}
        Map<String,Object> status=map("apiStatus",apiStatus,"apiVersion",apiVersion,"bindingState",!installationObserved?"NOT_VERIFIED":(installation==null?"NO_BINDING_OBSERVED":"BOUND_OBSERVED"),"listenerRegisteredByThisInstance",listener,"appAckMode",mode,"serverRegistrationState","NOT_EXPOSED","deviceProvisioningState","NOT_EXPOSED");
        if(ids)status.put("installationId",privateHistory?installation:exportId(installation));
        return map("schema",1,"capturedAtMs",clock.now(),"scope","APP_LOCAL_DIAGNOSTICS_NOT_SYSTEM_INBOX","payloadIncluded",privateHistory,"status",status,"counters",map("observedUnique",observedCount,"messageReads",readCount,"appAckSuccess",ackCount,"callbacks",callbackCount),"messages",rows,"events",log);
    }
    @SuppressWarnings("unchecked") void restore(Map<String,Object> state){
        // No mode/listener restoration: every launch is manual/read-only.
        Object counter=state.get("counters");if(counter instanceof Map){Map<String,Object> c=(Map<String,Object>)counter;observedCount=num(c.get("observedUnique"));readCount=num(c.get("messageReads"));ackCount=num(c.get("appAckSuccess"));callbackCount=num(c.get("callbacks"));}
        Object rows=state.get("messages");if(rows instanceof List)for(Object item:(List<?>)rows){if(!(item instanceof Map))continue;Map<String,Object> x=(Map<String,Object>)item;String id=(String)x.get("messageId");boolean exposed=!Boolean.FALSE.equals(x.get("messageIdExposed"));if(!exposed)id=(String)x.get("localObservationId");if(id==null||id.length()>256)continue;Message m=new Message(id,(String)x.get("installationId"),num(x.get("sequence")),(String)x.get("payload"));m.idExposed=exposed;m.payloadIdentity=String.valueOf(x.get("payloadIdentity"));m.ackBasis=String.valueOf(x.get("appAckBasis"));m.firstSeen=num(x.get("firstSeenMs"));m.readAt=num(x.get("readAtMs"));m.ackAt=num(x.get("appAckAtMs"));m.callbacks=(int)num(x.get("callbacks"));m.reads=(int)num(x.get("reads"));String ack=String.valueOf(x.get("appAckState"));m.ack=ack.equals("ACKED")?"ACKED":"RESTORED_NOT_ACKED";messages.put(id,m);while(messages.size()>MAX_MESSAGES)messages.remove(messages.keySet().iterator().next());}
        Object logs=state.get("events");if(logs instanceof List)for(Object e:(List<?>)logs){if(e instanceof Map){Map<String,Object> x=(Map<String,Object>)e;events.add(map("timeMs",num(x.get("timeMs")),"type",safe(String.valueOf(x.get("type"))),"method",safe(String.valueOf(x.get("method"))),"outcome",safe(String.valueOf(x.get("outcome"))),"correlationId",cut((String)x.get("correlationId"),256),"exceptionType",x.get("exceptionType")==null?null:safe(String.valueOf(x.get("exceptionType")))));while(events.size()>MAX_EVENTS)events.remove(0);}}
    }
    static long num(Object x){return x instanceof Number?Math.max(0,((Number)x).longValue()):0;}
}
