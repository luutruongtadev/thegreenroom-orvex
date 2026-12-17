import io.camunda.zeebe.process.test.engine.EngineFactory;
import io.camunda.zeebe.protocol.record.value.*;
import java.time.Duration;
import java.util.*;

class Compare8 {
  // A broker idle notification can precede the timer completion record.
  static void awaitCompletion(io.camunda.zeebe.process.test.api.ZeebeTestEngine engine,
                              long key, String process) throws Exception {
    for (int i = 0; i < 100; i++) {
      for (var r : engine.getRecordStreamSource().getRecords()) {
        if (r.getValue() instanceof ProcessInstanceRecordValue p && p.getProcessInstanceKey()==key
            && p.getElementId().equals(process) && r.getIntent().name().equals("ELEMENT_COMPLETED")) return;
      }
      Thread.sleep(50);
    }
    throw new IllegalStateException("Completion not observed: " + process);
  }
  public static void main(String[] args) throws Exception {
    var engine = EngineFactory.create();
    engine.start();
    try (var client = engine.createClient()) {
      client.newDeployResourceCommand().addResourceFile("order.bpmn").addResourceFile("tier.dmn").send().join();
      for (int amount : new int[]{99,100,101}) {
        var key=client.newCreateInstanceCommand().bpmnProcessId("ReviewOrder").latestVersion()
            .variables(Map.of("amount",amount)).send().join().getProcessInstanceKey();
        var wait=Duration.ofSeconds(10);
        engine.waitForIdleState(wait);
        engine.increaseTime(Duration.ofSeconds(3601));
        engine.waitForIdleState(wait);
        awaitCompletion(engine,key,"ReviewOrder");
        var path=new ArrayList<String>();
        String result=null;
        boolean done=false;
        long delay=0;
        for(var r:engine.getRecordStreamSource().getRecords()){
          if(r.getValue() instanceof ProcessInstanceRecordValue p && p.getProcessInstanceKey()==key && r.getIntent().name().equals("ELEMENT_COMPLETED")){
            if(p.getElementId().equals("ReviewOrder")) done=true;
            else path.add(p.getElementId());
          }
          if(r.getValue() instanceof VariableRecordValue v && v.getProcessInstanceKey()==key && v.getName().equals("tierResult"))result=v.getValue();
          if(r.getValue() instanceof TimerRecordValue t && t.getProcessInstanceKey()==key && r.getIntent().name().equals("CREATED"))delay+=Math.round((t.getDueDate()-r.getTimestamp())/1000.0);
        }
        System.out.println("TRACE "+amount+" "+String.join(",",path)+" "+result+" "+delay+" "+done);
      }
      client.newDeployResourceCommand().addResourceFile("multi8.bpmn").send().join();
      long review = client.newCreateInstanceCommand().bpmnProcessId("MultiReview").latestVersion()
          .send().join().getProcessInstanceKey();
      engine.waitForIdleState(Duration.ofSeconds(10));
      var values = new ArrayList<Integer>();
      for (int attempt = 0; values.size() < 3 && attempt < 60; attempt++) {
        var jobs = client.newActivateJobsCommand().jobType("review").maxJobsToActivate(3-values.size())
            .send().join().getJobs();
        if (jobs.isEmpty()) Thread.sleep(75);
        for (var job : jobs) {
          if (job.getProcessInstanceKey() != review) throw new IllegalStateException("Unexpected review job");
          values.add(((Number) job.getVariablesAsMap().get("reviewer")).intValue());
          client.newCompleteCommand(job.getKey()).send().join();
        }
      }
      awaitCompletion(engine, review, "MultiReview");
      Collections.sort(values);
      System.out.println("MULTI " + String.join(",", values.stream().map(Object::toString).toList()) + " true");
      for (String file:args) {
        if(java.nio.file.Path.of(file).getFileName().toString().equals("146.bpmn")){
          try {
            client.newDeployResourceCommand().addResourceFile(file).send().join();
            throw new IllegalStateException("Expected invalid diagram to be rejected");
          } catch (RuntimeException error) {
            if(!error.toString().contains("stroke"))throw error;
            System.out.println("PUBLIC 146.bpmn REJECTED");
            continue;
          }
        }
        var def=client.newDeployResourceCommand().addResourceFile(file).send().join().getProcesses().getFirst();
        var key=client.newCreateInstanceCommand().processDefinitionKey(def.getProcessDefinitionKey()).send().join().getProcessInstanceKey();
        engine.waitForIdleState(Duration.ofSeconds(10));
        var name=java.nio.file.Path.of(file).getFileName().toString();
        var jobs=switch(name) {
          case "057.bpmn" -> List.of("benchmark-task");
          case "061.bpmn" -> Collections.nCopies(10,"benchmark-task");
          case "143.bpmn" -> List.of("io.camunda.zeebe:userTask");
          case "152.bpmn" -> List.of("task");
          case "153.bpmn" -> List.of("collect-money","fetch-items","ship-parcel");
          default -> List.<String>of();
        };
        for (int i=0; i<jobs.size(); i++) {
          if (name.equals("061.bpmn") && (i==3 || i==6)) engine.increaseTime(Duration.ofMinutes(21));
          for(int attempt=0;;attempt++){
            if(attempt>60) throw new IllegalStateException("Job not found "+name+" job "+i);
            var batch=client.newActivateJobsCommand().jobType(jobs.get(i)).maxJobsToActivate(1)
              .timeout(Duration.ofMinutes(2)).send().join().getJobs();
            if(batch.isEmpty()){Thread.sleep(75); continue;}
            var job=batch.getFirst();
            if (job.getProcessInstanceKey()!=key) throw new IllegalStateException("Unexpected instance");
            client.newCompleteCommand(job.getKey()).send().join();
            break;
          }
          engine.waitForIdleState(Duration.ofSeconds(10));
        }
        engine.increaseTime(Duration.ofSeconds(2));
        awaitCompletion(engine,key,def.getBpmnProcessId());
        engine.waitForIdleState(Duration.ofSeconds(10));
        var path=new ArrayList<String>();
        boolean done=false;
        long delay=0;
        for(var r:engine.getRecordStreamSource().getRecords()){
          if(r.getValue() instanceof ProcessInstanceRecordValue p && p.getProcessInstanceKey()==key && r.getIntent().name().equals("ELEMENT_COMPLETED")){
            if(p.getElementId().equals(def.getBpmnProcessId())) done=true;
            else path.add(p.getElementId());
          }
          if(r.getValue() instanceof TimerRecordValue t && t.getProcessInstanceKey()==key && r.getIntent().name().equals("CREATED"))delay+=Math.round((t.getDueDate()-r.getTimestamp())/1000.0);
        }
        System.out.println("PUBLIC "+java.nio.file.Path.of(file).getFileName()+" "+String.join(",",path)+" "+delay+" "+done);
      }
    } catch(Exception failure) {
      failure.printStackTrace();
      System.exit(1);
    } finally { engine.stop(); }
    System.exit(0); // embedded transport leaves background threads on some JDKs
  }
}
