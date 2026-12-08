// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;
import javax.net.ssl.HttpsURLConnection;
import java.net.URL;
import java.io.*;
import java.nio.charset.StandardCharsets;
/** Application-backend grant exchange. Credential is supplied by the app's authenticated user session. */
public final class HttpsGrantProvider implements SystemPush.RegistrationGrantProvider {
 private final Config config; private final String userCredential;
 public HttpsGrantProvider(Config config,String userCredential){this.config=config;this.userCredential=userCredential;if(userCredential==null||userCredential.isEmpty()||userCredential.length()>8192||userCredential.indexOf('\r')>=0||userCredential.indexOf('\n')>=0)throw new IllegalArgumentException("APP_AUTH_REQUIRED");}
 public String obtainGrant(String request)throws Exception{
  HttpsURLConnection c=(HttpsURLConnection)new URL(config.grantEndpoint).openConnection();c.setInstanceFollowRedirects(false);c.setConnectTimeout(5000);c.setReadTimeout(5000);c.setRequestMethod("POST");c.setDoOutput(true);c.setRequestProperty("Content-Type","application/json");c.setRequestProperty("Authorization","Bearer "+userCredential);byte[] data=request.getBytes(StandardCharsets.UTF_8);if(data.length>4096)throw new PushException("REQUEST_BOUND");c.setFixedLengthStreamingMode(data.length);
  try{try(OutputStream out=c.getOutputStream()){out.write(data);}if(c.getResponseCode()!=200)throw new PushException("GRANT_REJECTED");try(InputStream in=c.getInputStream()){ByteArrayOutputStream out=new ByteArrayOutputStream();byte[] b=new byte[1024];int n;long deadline=System.nanoTime()+10000000000L;while((n=in.read(b))!=-1){if(out.size()+n>8192||System.nanoTime()>deadline)throw new PushException("GRANT_BOUND");out.write(b,0,n);}return out.toString("UTF-8");}}finally{c.disconnect();}
 }
}
