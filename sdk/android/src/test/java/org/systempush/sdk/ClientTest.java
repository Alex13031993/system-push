// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import java.util.concurrent.*;
import static org.junit.Assert.*;
@RunWith(RobolectricTestRunner.class) @Config(sdk=35,manifest=Config.NONE)
public class ClientTest {
 static class Fake implements Provider {
  int mutations,acks,closed;String state="UNREGISTERED";
  public String kind(){return "native";}public int apiVersion(){return 3;}public String installationId(){return "ins_test";}public String pendingMessage(){return "payload";}
  public void acknowledgeApplicationMessage(String id){acks++;}public void setListener(Executor e,SystemPush.MessageListener l){}
  public String prepareRegistration(org.systempush.sdk.Config c){mutations++;state="PREPARED";return "{\"request_id\":\"req_test\",\"request_digest\":\"digest\"}";}
  public void submitGrant(String grant){mutations++;state="REGISTERED";}public String registrationState(){return "{\"state\":\""+state+"\",\"installation_id\":\"ins_test\"}";}public void retryRegistration(){mutations++;}public void close(){closed++;}
 }
 @Test public void readOnlyThenExplicitEnrollmentAndSeparateAppAck()throws Exception{Fake p=new Fake();SystemPush.Client c=new SystemPush.Client(null,p);assertEquals(3,c.getApiVersion());assertEquals("ins_test",c.getInstallationId());assertEquals("payload",c.readPendingMessage());assertEquals(0,p.mutations);assertEquals("ins_test",c.register(request->"grant").get(2,TimeUnit.SECONDS));assertEquals(2,p.mutations);assertEquals(0,p.acks);c.acknowledge("message");assertEquals(1,p.acks);c.close();assertEquals(1,p.closed);try{c.register(r->"grant");fail();}catch(PushException expected){}}
 @Test public void unknownProviderNeverSilentlyFallsBack(){String raw="{\"config_version\":1,\"project\":{\"project_id\":\"p\"},\"application\":{\"application_id\":\"a\",\"package_name\":\"com.test.app\",\"signing_cert_sha256\":\""+"0".repeat(64)+"\"},\"service\":{\"provider_id\":\"native-default\",\"api_version\":2},\"enrollment\":{\"endpoint\":\"https://backend.example/grants\"},\"transport_policy\":{\"allowed\":[\"native\"],\"preferred\":\"native\",\"allow_google_fallback\":false}}";assertEquals("p",org.systempush.sdk.Config.parse(raw).projectId);try{org.systempush.sdk.Config.parse(raw.replace("https://","http://"));fail();}catch(IllegalArgumentException expected){}try{org.systempush.sdk.Config.parse(raw.replace("native\"],","unexpected\"],"));fail();}catch(IllegalArgumentException expected){}}
 @Test public void lostServerBindingFailsClosed()throws Exception{Fake p=new Fake(){public void submitGrant(String g){state="RECOVERY_REQUIRED";}};SystemPush.Client c=new SystemPush.Client(null,p);try{c.register(r->"grant").get(2,TimeUnit.SECONDS);fail();}catch(ExecutionException e){assertTrue(e.getCause() instanceof PushException);}finally{c.close();}}
 @Test public void initializeChecksActualPackageAndSignerWithoutEnrollment()throws Exception{
  android.content.Context base=org.robolectric.RuntimeEnvironment.getApplication();android.content.pm.PackageInfo info=new android.content.pm.PackageInfo();info.packageName="com.test.app";info.applicationInfo=new android.content.pm.ApplicationInfo();info.applicationInfo.packageName=info.packageName;info.applicationInfo.uid=10123;info.signingInfo=new android.content.pm.SigningInfo();android.content.pm.Signature signer=new android.content.pm.Signature(new byte[]{1,2,3});((org.robolectric.shadows.ShadowSigningInfo)org.robolectric.shadow.api.Shadow.extract(info.signingInfo)).setSignatures(new android.content.pm.Signature[]{signer});org.robolectric.Shadows.shadowOf(base.getPackageManager()).installPackage(info);
  android.content.Context context=new android.content.ContextWrapper(base){public android.content.Context getApplicationContext(){return this;}public String getPackageName(){return "com.test.app";}public Object getSystemService(String name){return new android.app.push.SystemPushManager();}};
  StringBuilder cert=new StringBuilder();for(byte b:java.security.MessageDigest.getInstance("SHA-256").digest(signer.toByteArray()))cert.append(String.format("%02x",b&255));
  org.json.JSONObject value=new org.json.JSONObject().put("config_version",1).put("project",new org.json.JSONObject().put("project_id","p")).put("application",new org.json.JSONObject().put("application_id","a").put("package_name","com.test.app").put("signing_cert_sha256",cert.toString())).put("service",new org.json.JSONObject().put("provider_id","native-default").put("api_version",2)).put("enrollment",new org.json.JSONObject().put("endpoint","https://backend.example/grant")).put("transport_policy",new org.json.JSONObject().put("allowed",new org.json.JSONArray().put("native")).put("preferred","native").put("allow_google_fallback",false));
  SystemPush.Client client=SystemPush.initialize(context,org.systempush.sdk.Config.parse(value.toString()));assertEquals(3,client.getApiVersion());client.close();
  value.getJSONObject("application").put("signing_cert_sha256","0".repeat(64));try{SystemPush.initialize(context,org.systempush.sdk.Config.parse(value.toString()));fail();}catch(PushException e){assertEquals("SIGNATURE_MISMATCH",e.code);}
 }


 @Test public void actualNorthboundGeneratedConfigurationIsAccepted()throws Exception {
  String path=System.getenv("SYSTEM_PUSH_INTEGRATED_CONFIG");
  org.junit.Assume.assumeTrue("integrated public config supplied by Go E2E",path!=null&&!path.isEmpty());
  String raw=new String(java.nio.file.Files.readAllBytes(java.nio.file.Paths.get(path)),java.nio.charset.StandardCharsets.UTF_8);
  org.systempush.sdk.Config config=org.systempush.sdk.Config.parse(raw);
  assertEquals("integrated_project",config.projectId);assertEquals("integrated_app",config.applicationId);
  assertEquals("com.pushservice.p5e2e",config.packageName);assertEquals("native-default",config.providerId);
  assertEquals("https://hooks.example/enrollment/grant",config.grantEndpoint);
  assertEquals(java.util.Collections.singleton("native"),config.allowedProviders);assertFalse(config.googleFallback);
  org.json.JSONObject changed=new org.json.JSONObject(raw);changed.getJSONObject("service").put("api_version",3);
  try{org.systempush.sdk.Config.parse(changed.toString());fail("frameworkAPI3 must not replace wire contract2");}catch(IllegalArgumentException expected){}
 }
}
