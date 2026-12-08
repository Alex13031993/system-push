// SPDX-License-Identifier: Apache-2.0

package org.systempush.sdk;

import android.content.Context;
import org.json.*;
import java.io.*;
import java.net.URI;
import java.util.*;

/** Public, non-authorizing application configuration. */
public final class Config {
    public final String projectId, applicationId, packageName, signingCertificate, providerId, grantEndpoint;
    public final Set<String> allowedProviders;
    public final String preferredProvider;
    public final boolean googleFallback;
    private Config(JSONObject root) throws Exception {
        keys(root,"config_version","project","application","service","enrollment","transport_policy");
        if(root.getInt("config_version")!=1)throw new IllegalArgumentException("UNSUPPORTED_CONFIG_VERSION");
        JSONObject project=root.getJSONObject("project"), app=root.getJSONObject("application"),service=root.getJSONObject("service"),enroll=root.getJSONObject("enrollment"),policy=root.getJSONObject("transport_policy");
        keys(project,"project_id");keys(app,"application_id","package_name","signing_cert_sha256");keys(service,"provider_id","api_version");keys(enroll,"endpoint");keys(policy,"allowed","preferred","allow_google_fallback");
        projectId=id(project.getString("project_id"));applicationId=id(app.getString("application_id"));packageName=app.getString("package_name");signingCertificate=app.getString("signing_cert_sha256");providerId=id(service.getString("provider_id"));
        if(!packageName.matches("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")||!signingCertificate.matches("[a-f0-9]{64}")||service.getInt("api_version")!=2)throw new IllegalArgumentException("INVALID_CONFIG_IDENTITY");
        grantEndpoint=enroll.getString("endpoint");URI uri=new URI(grantEndpoint);if(!"https".equals(uri.getScheme())||uri.getHost()==null||uri.getUserInfo()!=null||uri.getFragment()!=null||uri.getQuery()!=null)throw new IllegalArgumentException("HTTPS_REQUIRED");
        Set<String> allowed=new LinkedHashSet<>();JSONArray a=policy.getJSONArray("allowed");if(a.length()==0||a.length()>3)throw new IllegalArgumentException("INVALID_PROVIDER_POLICY");for(int i=0;i<a.length();i++){String s=a.getString(i);if(!Arrays.asList("native","companion","gms_bridge").contains(s)||!allowed.add(s))throw new IllegalArgumentException("INVALID_PROVIDER_POLICY");}
        preferredProvider=policy.getString("preferred");googleFallback=policy.getBoolean("allow_google_fallback");if(!allowed.contains(preferredProvider)||(!googleFallback&&preferredProvider.equals("gms_bridge")))throw new IllegalArgumentException("INVALID_PROVIDER_POLICY");allowedProviders=Collections.unmodifiableSet(allowed);
    }
    public static Config parse(String json){try{return new Config(new JSONObject(json));}catch(Exception e){throw new IllegalArgumentException("INVALID_SYSTEM_PUSH_CONFIG",e);}}
    public static Config load(Context context){try(InputStream in=context.getAssets().open("system-push.json")){ByteArrayOutputStream out=new ByteArrayOutputStream();byte[] b=new byte[4096];int n;while((n=in.read(b))!=-1){if(out.size()+n>16384)throw new IOException("configuration bound");out.write(b,0,n);}return parse(out.toString("UTF-8"));}catch(IOException e){throw new IllegalArgumentException("SYSTEM_PUSH_CONFIG_NOT_FOUND",e);}}
    private static String id(String value){if(!value.matches("[A-Za-z0-9_-]{1,128}"))throw new IllegalArgumentException("INVALID_ID");return value;}
    private static void keys(JSONObject o,String... names){Set<String> expected=new HashSet<>(Arrays.asList(names));if(o.length()!=expected.size())throw new IllegalArgumentException("UNKNOWN_OR_MISSING_CONFIG_MEMBER");Iterator<String> i=o.keys();while(i.hasNext())if(!expected.contains(i.next()))throw new IllegalArgumentException("UNKNOWN_CONFIG_MEMBER");}
}
