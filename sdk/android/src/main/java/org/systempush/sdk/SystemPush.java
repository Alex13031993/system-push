// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import android.content.Context;
import android.content.pm.*;
import org.json.*;
import java.security.MessageDigest;
import java.util.concurrent.*;

/** Public SDK entry point. Initialization is read-only; registration is explicit. */
public final class SystemPush {
    private SystemPush(){}
    public interface MessageListener {void onMessageAvailable(String messageId);}
    public interface RegistrationGrantProvider {String obtainGrant(String safeRequestJson) throws Exception;}
    public static Provider inspect(Context context){return new NativeProvider(context);}
    public static Client initialize(Context context){return initialize(context,Config.load(context));}
    public static Client initialize(Context context,Config config){
        if(!context.getPackageName().equals(config.packageName))throw new PushException("PACKAGE_MISMATCH");
        try{PackageInfo p=context.getPackageManager().getPackageInfo(context.getPackageName(),PackageManager.GET_SIGNING_CERTIFICATES);android.content.pm.Signature[] signers=p.signingInfo.getApkContentsSigners();if(signers.length!=1)throw new PushException("MULTIPLE_SIGNERS_UNSUPPORTED");byte[] hash=MessageDigest.getInstance("SHA-256").digest(signers[0].toByteArray());StringBuilder b=new StringBuilder();for(byte v:hash)b.append(String.format(java.util.Locale.ROOT,"%02x",v&255));if(!b.toString().equals(config.signingCertificate))throw new PushException("SIGNATURE_MISMATCH");}catch(PushException e){throw e;}catch(Exception e){throw new PushException("IDENTITY_UNAVAILABLE",e);}
        // Deferred providers are explicit unsupported outcomes, never silent fallback.
        if(!config.allowedProviders.contains("native")||!config.preferredProvider.equals("native"))throw new PushException("PROVIDER_NOT_IMPLEMENTED");
        return new Client(config,new NativeProvider(context));
    }
    public static final class Client implements AutoCloseable {
        private final Config config;private final Provider provider;private final ScheduledExecutorService worker=Executors.newScheduledThreadPool(1);private volatile boolean closed;private CompletableFuture<String> registration;
        Client(Config config,Provider provider){this.config=config;this.provider=provider;}
        private void requireOpen(){if(closed)throw new PushException("CLIENT_CLOSED");}
        public String getInstallationId(){requireOpen();return provider.installationId();}
        public int getApiVersion(){requireOpen();return provider.apiVersion();}
        public String readPendingMessage(){requireOpen();return provider.pendingMessage();}
        public void acknowledge(String messageId){requireOpen();provider.acknowledgeApplicationMessage(messageId);}
        public void onMessage(Executor executor,MessageListener listener){requireOpen();provider.setListener(executor,listener);}
        public void clearMessageListener(){provider.setListener(Runnable::run,null);}
        public String getRegistrationState(){requireOpen();return provider.registrationState();}
        public synchronized CompletableFuture<String> register(RegistrationGrantProvider grants){
            if(closed)throw new PushException("CLIENT_CLOSED");if(registration!=null&&!registration.isDone())return registration;
            registration=new CompletableFuture<>();CompletableFuture<String> result=registration;
            worker.execute(()->{try{requireOpen();String request=provider.prepareRegistration(config);JSONObject state=new JSONObject(provider.registrationState());if("REGISTERED".equals(state.optString("state"))){result.complete(state.getString("installation_id"));return;}String grant=grants.obtainGrant(request);requireOpen();provider.submitGrant(grant);poll(result,System.nanoTime()+TimeUnit.SECONDS.toNanos(60));}catch(Exception e){result.completeExceptionally(e instanceof PushException?e:new PushException("REGISTRATION_FAILED",e));}});return result;
        }
        private void poll(CompletableFuture<String> result,long deadline){
            if(result.isDone())return;if(closed){result.completeExceptionally(new PushException("CLIENT_CLOSED"));return;}
            try{JSONObject state=new JSONObject(provider.registrationState());String s=state.getString("state");if(s.equals("REGISTERED")){result.complete(state.getString("installation_id"));return;}if(s.equals("RECOVERY_REQUIRED")||s.equals("REVOKED")||s.equals("PERMISSION_DENIED")||s.equals("RETRYABLE")){result.completeExceptionally(new PushException(s));return;}if(System.nanoTime()>=deadline){result.completeExceptionally(new PushException("REGISTRATION_PENDING"));return;}worker.schedule(()->poll(result,deadline),250,TimeUnit.MILLISECONDS);}catch(Exception e){result.completeExceptionally(new PushException("REGISTRATION_FAILED",e));}
        }
        public synchronized void close(){if(closed)return;closed=true;if(registration!=null&&!registration.isDone())registration.completeExceptionally(new PushException("CLIENT_CLOSED"));provider.close();worker.shutdownNow();}
    }
}
