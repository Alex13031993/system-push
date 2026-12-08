// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.Context;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.os.Environment;
import android.os.FileUtils;
import android.os.SystemProperties;
import android.os.UserHandle;
import android.util.AtomicFile;
import android.util.Base64;
import org.json.*;
import javax.net.ssl.HttpsURLConnection;
import java.io.*;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.UUID;
import java.util.concurrent.*;

/** Durable product enrollment owned by system_server, never by an application/transport. */
final class ProductEnrollmentController {
    private static final String PROVIDER="native-default";
    private final Context context;
    private final PushManagerCore core;
    private final SystemInbox inbox;
    private final PushDeviceIdentityController identity;
    private final Runnable activate;
    private final File directory;
    interface Exchange {JSONObject post(String path,JSONObject body)throws Exception;}
    private final Exchange exchange;
    private final ThreadPoolExecutor jobs=new ThreadPoolExecutor(1,1,0,TimeUnit.MILLISECONDS,
            new ArrayBlockingQueue<>(8),r->{Thread t=new Thread(r,"SystemPushEnrollment");t.setDaemon(true);return t;});
    private final java.util.Set<String> running=new java.util.HashSet<>();
    ProductEnrollmentController(Context context,PushManagerCore core,SystemInbox inbox,
            PushDeviceIdentityController identity,Runnable activate) {
        this(context,core,inbox,identity,activate,new File(Environment.getDataSystemDeDirectory(UserHandle.USER_SYSTEM),"push-enrollment"),null);
    }
    // Package-private test seam; never exposed through Binder or application configuration.
    ProductEnrollmentController(Context context,PushManagerCore core,SystemInbox inbox,
            PushDeviceIdentityController identity,Runnable activate,File directory,Exchange exchange) {
        this.context=context;this.core=core;this.inbox=inbox;this.identity=identity;this.activate=activate;
        this.directory=directory;this.exchange=exchange;
    }

    private PackageInfo owner(CallerIdentity caller)throws Exception{
        if(UserHandle.getUserId(caller.uid)!=0)throw new SecurityException("UNSUPPORTED_USER");
        String[] packages=context.getPackageManager().getPackagesForUid(caller.uid);
        if(packages==null||packages.length!=1||!packages[0].equals(caller.packageName)||context.getPackageManager().getPackageUid(caller.packageName,0)!=caller.uid)throw new SecurityException("SHARED_UID_UNSUPPORTED");
        PackageInfo p=context.getPackageManager().getPackageInfo(caller.packageName,PackageManager.GET_SIGNING_CERTIFICATES);
        if(p.signingInfo==null||p.signingInfo.getApkContentsSigners().length!=1)throw new SecurityException("MULTIPLE_SIGNERS_UNSUPPORTED");
        byte[] cert=MessageDigest.getInstance("SHA-256").digest(p.signingInfo.getApkContentsSigners()[0].toByteArray());StringBuilder hex=new StringBuilder();for(byte b:cert)hex.append(String.format(java.util.Locale.ROOT,"%02x",b&255));if(!hex.toString().equals(caller.signingCertificateSha256))throw new SecurityException("SIGNER_CHANGED");return p;
    }
    private String generation(CallerIdentity c,PackageInfo p)throws Exception{return hash(c.packageName+"\n"+c.uid+"\n"+c.signingCertificateSha256+"\n"+p.firstInstallTime);}
    private static String hash(String value)throws Exception{byte[] bytes=MessageDigest.getInstance("SHA-256").digest(value.getBytes(StandardCharsets.UTF_8));StringBuilder b=new StringBuilder();for(byte v:bytes)b.append(String.format(java.util.Locale.ROOT,"%02x",v&255));return b.toString();}
    private AtomicFile file(String pkg)throws Exception{return new AtomicFile(new File(directory,hash(pkg)+".json"));}
    private JSONObject load(String pkg)throws Exception{AtomicFile f=file(pkg);if(!f.exists())return null;try(InputStream in=f.openRead()){ByteArrayOutputStream b=new ByteArrayOutputStream();byte[] buf=new byte[4096];int n;while((n=in.read(buf))!=-1){if(b.size()+n>32768)throw new IOException("registration state bound");b.write(buf,0,n);}return new JSONObject(b.toString("UTF-8"));}}
    private void save(String pkg,JSONObject value)throws Exception{
        if(!directory.exists()&&!directory.mkdirs())throw new IOException("cannot create registration directory");
        if(FileUtils.setPermissions(directory.getPath(),0700,-1,-1)!=0)throw new IOException("cannot protect registration directory");
        byte[] data=value.toString().getBytes(StandardCharsets.UTF_8);if(data.length>32768)throw new IOException("registration state bound");
        AtomicFile f=file(pkg);FileOutputStream out=null;try{out=f.startWrite();if(FileUtils.setPermissions(out.getFD(),0600,-1,-1)!=0)throw new IOException("cannot protect registration state");out.write(data);f.finishWrite(out);}catch(Exception e){if(out!=null)f.failWrite(out);throw e;}
    }
    private boolean sameOwner(JSONObject r,CallerIdentity c,String instance){return r.optInt("uid",-1)==c.uid&&r.optString("certificate").equals(c.signingCertificateSha256)&&r.optString("instance").equals(instance);}
    synchronized String prepare(CallerIdentity caller,String project,String app,String provider){
        try{
            if(!project.matches("[A-Za-z0-9_-]{1,128}")||!app.matches("[A-Za-z0-9_-]{1,128}")||!PROVIDER.equals(provider))throw new IllegalArgumentException("PROVIDER_OR_APPLICATION_UNSUPPORTED");
            origin();PackageInfo info=owner(caller);String instance=generation(caller,info);JSONObject previous=load(caller.packageName);
            if(previous!=null&&sameOwner(previous,caller,instance)){
                if(!previous.getString("project").equals(project)||!previous.getString("application").equals(app))throw new SecurityException("CONFIGURATION_CHANGED");
                String state=previous.getString("state");
                boolean refresh=state.equals("PERMISSION_DENIED")||(state.equals("RETRYABLE")&&previous.optString("last_error").equals("CONFLICT"));
                if(!state.equals("REGISTERED")&&!refresh)return publicRequest(previous);
            }
            String device="";try{device=identity.getAssignedDeviceId();}catch(IllegalStateException absent){if(!identity.isFreshProductIdentity())throw new IllegalStateException("RECOVERY_REQUIRED");}
            if(device.isEmpty()&&inbox.lastCommittedSequence()!=0)throw new IllegalStateException("RECOVERY_REQUIRED");
            JSONObject providerState=load("__provider");
            String serverGeneration=providerState!=null?providerState.optString("server_generation",""):"";
            if(providerState!=null&&!providerState.optString("spki").equals(identity.getPublicIdentity().getSpkiSha256()))throw new IllegalStateException("RECOVERY_REQUIRED");
            if(!device.isEmpty()&&serverGeneration.isEmpty())throw new IllegalStateException("RECOVERY_REQUIRED");
            PushDeviceIdentity.PublicIdentity key=identity.getPublicIdentity();String id="req_"+UUID.randomUUID().toString().replace("-","");
            JSONObject d=new JSONObject().put("version",1).put("request_id",id).put("project_id",project).put("application_id",app).put("package_name",caller.packageName).put("signing_cert_sha256",caller.signingCertificateSha256).put("provider_id",provider).put("device_public_key",key.getSubjectPublicKeyInfoBase64()).put("device_id",device).put("instance_id",instance).put("server_generation",serverGeneration);
            JSONObject r=new JSONObject().put("package",caller.packageName).put("uid",caller.uid).put("certificate",caller.signingCertificateSha256).put("instance",instance).put("project",project).put("application",app).put("request_id",id).put("descriptor",Base64.encodeToString(d.toString().getBytes(StandardCharsets.UTF_8),Base64.URL_SAFE|Base64.NO_PADDING|Base64.NO_WRAP)).put("digest",hash(d.toString())).put("state","PREPARED");
            String old=core.existingInstallationForEnrollment(caller.packageName);if(old!=null)r.put("previous_installation",old);
            if(previous!=null&&sameOwner(previous,caller,instance)&&previous.has("installation_id"))r.put("expected_installation",previous.getString("installation_id"));
            File[] records=directory.listFiles();if(previous==null&&records!=null&&records.length>=128)throw new IllegalStateException("RESOURCE_EXHAUSTED");
            save(caller.packageName,r);return publicRequest(r);
        }catch(SecurityException e){throw e;}catch(Exception e){throw new IllegalStateException(safe(e));}
    }
    private static String safe(Exception e){String s=e.getMessage();return s!=null&&s.matches("[A-Z_]{1,80}")?s:"REGISTRATION_UNAVAILABLE";}
    private String publicRequest(JSONObject r)throws Exception{return new JSONObject().put("request_id",r.getString("request_id")).put("request_digest",r.getString("digest")).toString();}
    synchronized String state(CallerIdentity caller){
        try{String instance=generation(caller,owner(caller));JSONObject r=load(caller.packageName);JSONObject out=new JSONObject().put("state","UNREGISTERED");if(r!=null&&sameOwner(r,caller,instance)){out.put("state",r.getString("state"));if(r.getString("state").equals("REGISTERED"))out.put("installation_id",r.getString("installation_id"));}return out.toString();}catch(Exception e){throw new IllegalStateException(safe(e));}
    }
    synchronized void submit(CallerIdentity caller,String grant){
        try{if(grant==null||grant.length()>8192)throw new IllegalArgumentException("INVALID_GRANT");JSONObject r=ownedPending(caller);if(!r.has("proof"))r.put("grant",new JSONObject(grant));r.put("state","PENDING");save(caller.packageName,r);schedule(caller,r.getString("request_id"));}catch(Exception e){throw new IllegalStateException(safe(e));}
    }
    synchronized void retry(CallerIdentity caller){try{JSONObject r=ownedPending(caller);if(!r.has("grant"))throw new IllegalStateException("GRANT_REQUIRED");r.put("state","PENDING");save(caller.packageName,r);schedule(caller,r.getString("request_id"));}catch(Exception e){throw new IllegalStateException(safe(e));}}
    private JSONObject ownedPending(CallerIdentity c)throws Exception{JSONObject r=load(c.packageName);if(r==null||!sameOwner(r,c,generation(c,owner(c))))throw new SecurityException("REGISTRATION_NOT_OWNED");return r;}
    private void schedule(CallerIdentity c,String request)throws Exception{
        if(running.contains(c.packageName))return;running.add(c.packageName);
        try{jobs.execute(()->run(c,request));}catch(RejectedExecutionException e){running.remove(c.packageName);throw new IllegalStateException("RESOURCE_EXHAUSTED");}
    }
    private void run(CallerIdentity c,String request){
        try{
            JSONObject r;synchronized(this){r=ownedPending(c);if(!request.equals(r.getString("request_id")))return;}
            JSONObject receipt=r.optJSONObject("receipt");
            if(receipt==null){
                JSONObject body=new JSONObject().put("descriptor",r.getString("descriptor")).put("grant",r.getJSONObject("grant"));
                if(!r.has("proof")){
                    JSONObject challenge=post("/v3/enrollment/challenge",body);if(!request.equals(challenge.getString("request_id")))throw new SecurityException("RESPONSE_MISMATCH");
                    byte[] nonce=Base64.decode(challenge.getString("nonce"),Base64.DEFAULT);if(nonce.length!=32||challenge.getLong("expires_at")*1000L<=System.currentTimeMillis())throw new IOException("expired challenge");
                    String signature=Base64.encodeToString(identity.signEnrollmentChallenge(nonce),Base64.NO_WRAP);r.put("proof",signature);synchronized(this){save(c.packageName,r);}
                }
                body.put("proof",r.getString("proof"));receipt=post("/v3/enrollment/complete",body);
                verifyReceipt(c,r,receipt);r.put("receipt",receipt);r.put("state","SERVER_COMMITTED");synchronized(this){save(c.packageName,r);}
            }
            verifyReceipt(c,r,receipt);
            // A server response cannot substitute a different key or assigned device ID.
            synchronized(this){
                JSONObject live=ownedPending(c);if(!request.equals(live.getString("request_id")))throw new SecurityException("STALE_REGISTRATION");
                String existing="";try{existing=identity.getAssignedDeviceId();}catch(IllegalStateException absent){}
                if(!existing.isEmpty()&&!existing.equals(receipt.getString("device_id")))throw new IllegalStateException("RECOVERY_REQUIRED");
                save("__provider",new JSONObject().put("server_generation",receipt.getString("server_generation")).put("spki",identity.getPublicIdentity().getSpkiSha256()));
                identity.completeProvisioning(receipt.getString("device_id"),identity.getPublicIdentity().getSpkiSha256());
            }
            synchronized(this){ownedPending(c);core.completeAuthorizedEnrollment(c,receipt.getString("installation_id"),r.optString("previous_installation",null));r.put("installation_id",receipt.getString("installation_id"));r.put("server_generation",receipt.getString("server_generation"));r.put("state","REGISTERED");save(c.packageName,r);}
            activate.run();
        }catch(Exception error){synchronized(this){try{JSONObject r=load(c.packageName);if(r!=null&&request.equals(r.optString("request_id"))){String code=safe(error);String state=code.equals("RECOVERY_REQUIRED")?"RECOVERY_REQUIRED":code.equals("PERMISSION_DENIED")?"PERMISSION_DENIED":"RETRYABLE";r.put("state",state).put("last_error",code);if(code.equals("PERMISSION_DENIED")||code.equals("GRANT_REQUIRED")){r.remove("proof");r.remove("grant");}save(c.packageName,r);}}catch(Exception ignored){/* fail closed; old journal remains */}}}
        finally{synchronized(this){running.remove(c.packageName);}}
    }
    synchronized void resumePending() {
        File[] files=directory.listFiles();if(files==null)return;
        int count=0;java.util.Set<String> seen=new java.util.HashSet<>();
        for(File entry:files){String name=entry.getName();if(name.endsWith(".json.bak"))name=name.substring(0,name.length()-4);if(!name.matches("[a-f0-9]{64}\\.json")||!seen.add(name))continue;if(++count>128)break;
            try{JSONObject r;try(InputStream in=new AtomicFile(new File(directory,name)).openRead()){ByteArrayOutputStream bytes=new ByteArrayOutputStream();byte[] b=new byte[4096];int n;while((n=in.read(b))!=-1){if(bytes.size()+n>32768)throw new IOException("state bound");bytes.write(b,0,n);}r=new JSONObject(bytes.toString("UTF-8"));}if(!r.has("package")||r.optString("state").equals("REGISTERED")||!r.has("grant"))continue;
                CallerIdentity c=new CallerIdentity(r.getInt("uid"),r.getString("package"),r.getString("certificate"));if(!sameOwner(r,c,generation(c,owner(c))))continue;
                schedule(c,r.getString("request_id"));
            }catch(Exception ignored){/* fail closed: no unsafe identity adoption */}
        }
    }

    private void verifyReceipt(CallerIdentity c,JSONObject r,JSONObject v)throws Exception{
        if(v.getInt("version")!=1||!v.getString("request_id").equals(r.getString("request_id"))||!v.getString("project_id").equals(r.getString("project"))||!v.getString("application_id").equals(r.getString("application"))||!v.getString("package_name").equals(c.packageName)||!v.getString("signing_cert_sha256").equals(c.signingCertificateSha256)||!v.getString("status").equals("registered")||!v.getString("device_id").matches("dev_[a-f0-9]{32}")||!v.getString("installation_id").matches("ins_[a-f0-9]{32}")||v.getString("server_generation").length()>128)throw new SecurityException("RESPONSE_MISMATCH");
        if(r.has("expected_installation")&&!r.getString("expected_installation").equals(v.getString("installation_id")))throw new SecurityException("RECOVERY_REQUIRED");
    }
    private URL origin()throws Exception{
        String host=SystemProperties.get("ro.system.push.host","").trim();int port=SystemProperties.getInt("ro.system.push.port",443);
        if(host.isEmpty()||!host.matches("[A-Za-z0-9.-]+")||port<1||port>65535)throw new IllegalStateException("PROVIDER_UNAVAILABLE");return new URL("https",host,port,"");
    }
    private JSONObject post(String path,JSONObject body)throws Exception{
        if(exchange!=null)return exchange.post(path,body);
        URL base=origin();HttpsURLConnection connection=(HttpsURLConnection)new URL(base,path).openConnection();connection.setInstanceFollowRedirects(false);connection.setConnectTimeout(5000);connection.setReadTimeout(5000);connection.setRequestMethod("POST");connection.setDoOutput(true);connection.setRequestProperty("Content-Type","application/json");byte[] data=body.toString().getBytes(StandardCharsets.UTF_8);if(data.length>16384)throw new IOException("request bound");connection.setFixedLengthStreamingMode(data.length);long deadline=System.nanoTime()+TimeUnit.SECONDS.toNanos(10);
        try{try(OutputStream out=connection.getOutputStream()){out.write(data);}int status=connection.getResponseCode();InputStream in=status>=200&&status<300?connection.getInputStream():connection.getErrorStream();if(in==null)throw new IOException("registration transport");ByteArrayOutputStream bytes=new ByteArrayOutputStream();try(InputStream input=in){byte[] b=new byte[1024];int n;while((n=input.read(b))!=-1){if(System.nanoTime()>deadline)throw new IOException("response deadline");if(bytes.size()+n>16384)throw new IOException("response bound");bytes.write(b,0,n);}}
            JSONObject response=new JSONObject(bytes.toString("UTF-8"));if(status!=200)throw new IllegalStateException(response.optString("error","REGISTRATION_UNAVAILABLE"));return response;
        }finally{connection.disconnect();}
    }
}
