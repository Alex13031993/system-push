// SPDX-License-Identifier: Apache-2.0

package com.pushservice.p5e2e;
import java.util.*;

/** Deterministic public-API fake tests; no device/service/provisioning changes. */
public final class LabStateTest {
    static final String ID="msg_00000000000000000000000000000001",OTHER="msg_00000000000000000000000000000002",INS="ins_11111111111111111111111111111111";
    static int cases;
    static void check(boolean b,String what){if(!b)throw new AssertionError(what);}
    static class Api implements LabState.Api {
        int versions,installations,registrations,listens,unlistens,reads,acks; boolean failVersion,failRead,failAck,failListen;
        String installation=INS,lastAck; LabState.Callback callback;LabState.Message next;
        public int version(){versions++;if(failVersion)throw new SecurityException("token=DO_NOT_EXPORT");return 2;}
        public String installation(){installations++;return installation;}
        public void register(String id){registrations++;installation=id;}
        public void listen(LabState.Callback c){listens++;if(failListen)throw new SecurityException("no permission");callback=c;}
        public void unlisten(){unlistens++;callback=null;}
        public LabState.Message pending(){reads++;if(failRead)throw new IllegalStateException("read failed");return next;}
        public void ack(String id){acks++;if(failAck)throw new IllegalStateException("not committed");lastAck=id;}
    }
    static class Timer implements LabState.Scheduler,LabState.Clock {
        long now=1000;List<Runnable> tasks=new ArrayList<>();List<Boolean> cancelled=new ArrayList<>();
        public long now(){return now;}
        public LabState.Cancel later(long delay,Runnable task){int i=tasks.size();tasks.add(task);cancelled.add(false);return ()->cancelled.set(i,true);}
        void fire(){now+=5000;List<Runnable> copy=new ArrayList<>(tasks);for(int i=0;i<copy.size();i++)if(!cancelled.get(i)){cancelled.set(i,true);copy.get(i).run();}}
    }
    static class Fixture {
        Api api=new Api();Timer timer=new Timer();LabState lab=new LabState(api,timer,timer,()->{});
        Fixture(){api.next=new LabState.Message(ID,INS,1,"{\"message_id\":\""+ID+"\",\"data\":{\"token\":\"DO_NOT_EXPORT\"}}");}
    }
    static void test(String name,Runnable r){r.run();cases++;System.out.println("PASS "+name);}
    public static void main(String[] args){
        test("startup status never registers/reads/listens/ACKs",()->{Fixture f=new Fixture();check(f.api.versions==0,"constructor called API");f.lab.lifecycle("CREATED");f.lab.refresh();check(f.api.versions==1&&f.api.installations==1,"status getters missing");check(f.api.registrations+f.api.listens+f.api.reads+f.api.acks==0,"startup mutation");check(f.lab.mode.equals("MANUAL"),"default test mode");});
        test("callback, read and manual ACK remain distinct",()->{Fixture f=new Fixture();f.lab.registerListener();f.api.callback.message(ID);check(f.lab.callbackCount==1&&f.api.reads==0&&f.api.acks==0,"callback consumed/ACKed");f.lab.readPending();check(f.lab.readCount==1&&f.api.acks==0,"manual read ACKed");f.lab.ack(ID);check(f.api.acks==1&&f.lab.ackCount==1,"manual ACK missing");f.lab.ack(ID);check(f.api.acks==1,"locally ACKed duplicate repeated");});
        test("auto mode ACKs actual pending ID, not a different callback ID",()->{Fixture f=new Fixture();f.lab.setMode("AUTO",5000);check(f.api.reads==0&&f.api.acks==0,"enabling mode mutated pending");f.api.next=new LabState.Message(OTHER,INS,2,"private");f.lab.callback(ID);check(OTHER.equals(f.api.lastAck),"wrong-message ACK correlation");check(f.lab.messages.get(ID).reads==0,"callback falsely counted as read");});
        test("delayed ACK waits and deduplicates schedules",()->{Fixture f=new Fixture();f.lab.setMode("DELAYED",5000);f.lab.callback(ID);f.lab.callback(ID);check(f.api.acks==0&&f.timer.tasks.size()==1,"early or duplicated delayed ACK");f.timer.fire();check(f.api.acks==1&&f.lab.ackCount==1,"delayed ACK result");});
        test("changing mode cancels pending delayed work",()->{Fixture f=new Fixture();f.lab.setMode("DELAYED",5000);f.lab.callback(ID);f.lab.setMode("MANUAL",5000);f.timer.fire();check(f.api.acks==0,"stale delayed ACK after mode change");});
        test("destroy cancels delayed ACK and unregisters only owned listener",()->{Fixture f=new Fixture();f.lab.registerListener();f.lab.setMode("DELAYED",5000);f.lab.callback(ID);f.lab.close();f.timer.fire();check(f.api.acks==0&&f.api.unlistens==1,"lifecycle cleanup");Fixture fresh=new Fixture();fresh.lab.close();check(fresh.api.unlistens==0,"unowned unregister");});
        test("failed API ACK is never counted as successful",()->{Fixture f=new Fixture();f.lab.readPending();f.api.failAck=true;f.lab.ack(ID);check(f.lab.ackCount==0&&f.lab.messages.get(ID).ack.equals("ACK_FAILED"),"false ACK success");});
        test("callback alone cannot be manually ACKed",()->{Fixture f=new Fixture();f.lab.callback(ID);f.lab.ack(ID);check(f.api.acks==0,"ACK without correlated read");});
        test("failed status is honest and export has no exception text",()->{Fixture f=new Fixture();f.api.failVersion=true;f.lab.refresh();check(f.lab.apiVersion==null&&f.lab.apiStatus.equals("NOT_VERIFIED"),"invented effective API");check(!f.lab.error.contains("DO_NOT_EXPORT"),"UI exception redaction");check(!f.lab.snapshot(true,false).toString().contains("DO_NOT_EXPORT"),"exception exported");});
        test("safe export excludes nested sensitive payload and supports ID omission",()->{Fixture f=new Fixture();f.lab.refresh();f.lab.readPending();String safe=f.lab.snapshot(true,false).toString();check(safe.contains(ID)&&!safe.contains("DO_NOT_EXPORT")&&!safe.contains("payload="),"payload exported or ID lost");String noIds=f.lab.snapshot(false,false).toString();check(!noIds.contains(ID)&&!noIds.contains(INS),"correlation opt-out leaked IDs");});
        test("nonstandard ID cannot leak authentication material through export",()->{Fixture f=new Fixture();f.api.next=new LabState.Message("Bearer-DO_NOT_EXPORT",INS,1,"DO_NOT_EXPORT");f.lab.readPending();check(!f.lab.snapshot(true,false).toString().contains("DO_NOT_EXPORT"),"nonstandard ID leaked");});
        test("persistent restore never re-enables mode/listener or performs API calls",()->{Fixture f=new Fixture();f.lab.setMode("DELAYED",5000);f.lab.callback(ID);Map<String,Object> saved=f.lab.snapshot(true,true);Fixture resumed=new Fixture();resumed.lab.restore(saved);check(resumed.lab.mode.equals("MANUAL")&&!resumed.lab.listener,"restored active mode");check(resumed.api.versions+resumed.api.listens+resumed.api.registrations+resumed.api.reads+resumed.api.acks==0,"restore API mutation");check(resumed.lab.messages.get(ID).payload.contains("DO_NOT_EXPORT"),"private history not restored");check(!resumed.lab.messages.get(ID).ack.equals("DELAY_PENDING"),"phantom delayed task restored");});
        test("bounded persistent history evicts old messages/events",()->{Fixture f=new Fixture();for(int i=0;i<700;i++)f.lab.callback("msg_"+String.format("%032x",i));check(f.lab.messages.size()==100&&f.lab.events.size()==500,"unbounded history");check(f.lab.observedCount==700&&f.lab.callbackCount==700,"counter semantics lost on eviction");});
        test("explicit registration only and invalid delay rejected",()->{Fixture f=new Fixture();f.lab.register(INS);check(f.api.registrations==1,"explicit register missing");f.lab.setMode("AUTO",0);check(f.lab.mode.equals("MANUAL"),"invalid delay enabled mode");f.api.failListen=true;f.lab.registerListener();check(!f.lab.listener,"listener failure counted successful");});
        test("pending null/failure never ACKs",()->{Fixture f=new Fixture();f.lab.setMode("AUTO",5000);f.api.next=null;f.lab.readPending();f.api.failRead=true;f.lab.readPending();check(f.api.acks==0&&f.lab.readCount==0,"failed/empty read counted or ACKed");});
        test("restored unstructured event text is not an export channel",()->{Fixture f=new Fixture();Map<String,Object> s=LabState.map("events",Arrays.asList(LabState.map("timeMs",1,"type","DO_NOT_EXPORT","method","DO_NOT_EXPORT","outcome","DO_NOT_EXPORT","correlationId","DO_NOT_EXPORT","exceptionType",null)));f.lab.restore(s);check(!f.lab.snapshot(true,false).toString().contains("DO_NOT_EXPORT"),"restored arbitrary event exported");});
        test("restored ordinary event does not invent exception status",()->{Fixture f=new Fixture();f.lab.lifecycle("STARTED");Fixture next=new Fixture();next.lab.restore(f.lab.snapshot(true,true));check(next.lab.events.get(0).get("exceptionType")==null,"null exception restored as text");});
        test("payload-only API manual read has no invented message identity or ACK",()->{Fixture f=new Fixture();f.api.next=new LabState.Message(null,null,0,"payload only");LabState.Message m=f.lab.readPending();check(!m.idExposed&&m.payloadIdentity.equals("NOT_EXPOSED"),"invented pending identity");f.lab.ack(m.id);check(f.api.acks==0&&f.lab.observedCount==0&&f.lab.readCount==1,"unidentified read ACKed/counted as message");Fixture restored=new Fixture();restored.lab.restore(f.lab.snapshot(true,true));check(!restored.lab.messages.values().iterator().next().idExposed,"local identity restored as public ID");});
        test("payload-only API opt-in AUTO preserves callback ACK with explicit unverified association",()->{Fixture f=new Fixture();f.api.next=new LabState.Message(null,null,0,"payload only");f.lab.setMode("AUTO",5000);f.lab.callback(ID);check(ID.equals(f.api.lastAck)&&f.lab.ackCount==1,"reference callback App ACK lost");check(f.lab.messages.get(ID).reads==0&&f.lab.messages.get(ID).ackBasis.contains("NOT_VERIFIED"),"invented payload association");check(f.lab.observedCount==1&&f.lab.readCount==1,"distinct observation accounting");});
        test("payload-only API delayed callback ACK and standalone read boundaries",()->{Fixture f=new Fixture();f.api.next=new LabState.Message(null,null,0,"payload only");f.lab.setMode("AUTO",5000);f.lab.readPending();check(f.api.acks==0,"standalone unidentified read ACKed");f.lab.setMode("DELAYED",5000);f.lab.callback(ID);check(f.api.acks==0&&f.timer.tasks.size()==1,"delay missing");f.timer.fire();check(ID.equals(f.api.lastAck),"delayed callback ACK missing");});
        System.out.println("ALL "+cases+" CASES PASS");
    }
}
