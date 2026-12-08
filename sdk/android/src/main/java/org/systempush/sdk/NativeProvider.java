// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import android.content.Context;
import java.lang.reflect.*;
import java.util.concurrent.Executor;

/** Uses only public SystemPushManager methods, never ServiceManager/raw Binder. */
public final class NativeProvider implements Provider {
    private final Object manager;
    private Object callback;
    private volatile long generation;
    public NativeProvider(Context context){manager=context.getApplicationContext().getSystemService("system_push");if(manager==null)throw new PushException("PROVIDER_UNAVAILABLE");int v=apiVersion();if(v<2||v>3)throw new PushException("UNSUPPORTED_API");}
    public String kind(){return "native";}
    private Object call(String name,Class<?>[] types,Object... args){try{return manager.getClass().getMethod(name,types).invoke(manager,args);}catch(InvocationTargetException e){Throwable cause=e.getCause();if(cause instanceof SecurityException)throw new PushException("PERMISSION_DENIED",cause);String code=cause==null?null:cause.getMessage();if(java.util.Arrays.asList("RECOVERY_REQUIRED","PROVIDER_UNAVAILABLE","GRANT_REQUIRED","RESOURCE_EXHAUSTED","REGISTRATION_UNAVAILABLE").contains(code))throw new PushException(code);throw new PushException("PLATFORM_CALL_FAILED",cause);}catch(ReflectiveOperationException e){throw new PushException("UNSUPPORTED_API",e);}}
    public int apiVersion(){return (Integer)call("getApiVersion",new Class<?>[0]);}
    public String installationId(){return (String)call("getInstallationId",new Class<?>[0]);}
    public String pendingMessage(){return (String)call("getPendingMessage",new Class<?>[0]);}
    public void acknowledgeApplicationMessage(String messageId){if(messageId==null||messageId.isEmpty())throw new IllegalArgumentException("messageId");call("acknowledgeMessage",new Class<?>[]{String.class},messageId);}
    public synchronized void setListener(Executor executor,SystemPush.MessageListener listener){
        long current=++generation;
        try{Class<?> type=Class.forName("android.app.push.SystemPushManager$MessageListener");if(callback!=null){call("unregisterMessageListener",new Class<?>[]{type},callback);callback=null;}if(listener==null)return;
            callback=Proxy.newProxyInstance(type.getClassLoader(),new Class<?>[]{type},(proxy,method,args)->{if(method.getName().equals("onMessageAvailable")){if(generation==current)listener.onMessageAvailable((String)args[0]);return null;}if(method.getName().equals("hashCode"))return System.identityHashCode(proxy);if(method.getName().equals("equals"))return proxy==args[0];if(method.getName().equals("toString"))return "SystemPushMessageListener";return null;});
            call("registerMessageListener",new Class<?>[]{Executor.class,type},executor,callback);
        }catch(ClassNotFoundException e){throw new PushException("UNSUPPORTED_API",e);}
    }
    private void enrollment(){if(apiVersion()<3)throw new PushException("ENROLLMENT_UNSUPPORTED");}
    public String prepareRegistration(Config c){enrollment();return (String)call("prepareRegistration",new Class<?>[]{String.class,String.class,String.class},c.projectId,c.applicationId,c.providerId);}
    public void submitGrant(String grantJson){enrollment();if(grantJson==null||grantJson.length()>8192)throw new IllegalArgumentException("grant bound");call("submitRegistrationGrant",new Class<?>[]{String.class},grantJson);}
    public String registrationState(){enrollment();return (String)call("getRegistrationState",new Class<?>[0]);}
    public void retryRegistration(){enrollment();call("retryRegistration",new Class<?>[0]);}
    public synchronized void close(){if(callback!=null)setListener(Runnable::run,null);}
}
