// SPDX-License-Identifier: Apache-2.0

package org.systempush.gradle
import org.junit.*
import org.junit.rules.TemporaryFolder
import org.gradle.testfixtures.ProjectBuilder
import org.gradle.api.GradleException
import groovy.json.JsonOutput
class GenerateTest {
 @Rule public TemporaryFolder tmp=new TemporaryFolder()
 private Map config(){[config_version:1,project:[project_id:'p'],application:[application_id:'a',package_name:'com.example.app',signing_cert_sha256:'0'*64],service:[provider_id:'native-default',api_version:2],enrollment:[endpoint:'https://backend.example/grant'],transport_policy:[allowed:['native'],preferred:'native',allow_google_fallback:false]]}
 private GenerateSystemPush task(Map c){def root=tmp.newFolder();def p=ProjectBuilder.builder().withProjectDir(root).build();def t=p.tasks.create('generateConfig',GenerateSystemPush);def f=new File(root,'system-push.json');f.text=JsonOutput.toJson(c);t.configuration.set(f);t.applicationPackage.set('com.example.app');t.output.set(new File(root,'out'));return t}
 @Test void generatesOnlyPublicAsset(){def t=task(config());t.generate();assert new File(t.output.get().asFile,'system-push.json').text.contains('native-default')}
 @Test void rejectsSecretField(){def c=config();c.enrollment.token='must-not-be-bundled';try{task(c).generate();Assert.fail()}catch(GradleException expected){}}
 @Test void rejectsPackageConfusion(){def c=config();c.application.package_name='com.other.app';try{task(c).generate();Assert.fail()}catch(GradleException expected){}}
 @Test void rejectsCleartext(){def c=config();c.enrollment.endpoint='http://backend.example';try{task(c).generate();Assert.fail()}catch(GradleException expected){}}
}
