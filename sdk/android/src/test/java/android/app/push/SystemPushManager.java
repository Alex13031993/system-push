// SPDX-License-Identifier: Apache-2.0

package android.app.push;
import java.util.concurrent.Executor;
/** Test double with exact public API names; no hidden Binder surface. */
public class SystemPushManager {
 public interface MessageListener {void onMessageAvailable(String id);}
 public String prepareRegistration(String project,String app,String provider){throw new IllegalStateException("RECOVERY_REQUIRED");}
 public int registrations,unregistrations;public MessageListener listener;
 public int getApiVersion(){return 3;}public String getInstallationId(){return "ins_native";}public String getPendingMessage(){return "payload";}public void acknowledgeMessage(String id){}
 public void registerMessageListener(Executor executor,MessageListener l){registrations++;listener=l;executor.execute(()->l.onMessageAvailable("msg_native"));}
 public void unregisterMessageListener(MessageListener l){if(listener!=l)throw new IllegalStateException();unregistrations++;listener=null;}
}
