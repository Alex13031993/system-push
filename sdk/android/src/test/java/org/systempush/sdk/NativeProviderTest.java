// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import android.content.*;
import android.app.push.SystemPushManager;
import org.junit.*;import org.junit.runner.RunWith;import org.robolectric.RobolectricTestRunner;import org.robolectric.RuntimeEnvironment;
import static org.junit.Assert.*;
@RunWith(RobolectricTestRunner.class) @org.robolectric.annotation.Config(sdk=35,manifest=org.robolectric.annotation.Config.NONE)
public class NativeProviderTest {
 @Test public void publicListenerLifecycle(){SystemPushManager m=new SystemPushManager();Context c=new ContextWrapper(RuntimeEnvironment.getApplication()){public Context getApplicationContext(){return this;}public Object getSystemService(String name){return m;}};NativeProvider p=new NativeProvider(c);assertEquals("ins_native",p.installationId());try{p.prepareRegistration(org.systempush.sdk.Config.parse("{\"config_version\":1,\"project\":{\"project_id\":\"p\"},\"application\":{\"application_id\":\"a\",\"package_name\":\"com.test.app\",\"signing_cert_sha256\":\""+"0".repeat(64)+"\"},\"service\":{\"provider_id\":\"native-default\",\"api_version\":2},\"enrollment\":{\"endpoint\":\"https://backend.example/grant\"},\"transport_policy\":{\"allowed\":[\"native\"],\"preferred\":\"native\",\"allow_google_fallback\":false}}"));fail();}catch(PushException expected){assertEquals("RECOVERY_REQUIRED",expected.code);}
 String[] seen={null};p.setListener(Runnable::run,id->seen[0]=id);assertEquals("msg_native",seen[0]);p.setListener(Runnable::run,id->{});assertEquals(2,m.registrations);assertEquals(1,m.unregistrations);p.close();assertEquals(2,m.unregistrations);p.close();assertEquals(2,m.unregistrations);}
}
