import io.camunda.zeebe.process.test.engine.EngineFactory;
import io.camunda.zeebe.protocol.record.value.*;
import java.time.Duration;
import java.util.*;

class Compare8 {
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
          if(r.getValue() instanceof TimerRecordValue t && t.getProcessInstanceKey()==key && r.getIntent().name().equals("CREATED"))delay=Math.round((t.getDueDate()-r.getTimestamp())/1000.0);
        }
        System.out.println("TRACE "+amount+" "+String.join(",",path)+" "+result+" "+delay+" "+done);
      }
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
        engine.increaseTime(Duration.ofSeconds(2));
        engine.waitForIdleState(Duration.ofSeconds(10));
        var path=new ArrayList<String>();
        boolean done=false;
        long delay=0;
        for(var r:engine.getRecordStreamSource().getRecords()){
          if(r.getValue() instanceof ProcessInstanceRecordValue p && p.getProcessInstanceKey()==key && r.getIntent().name().equals("ELEMENT_COMPLETED")){
            if(p.getElementId().equals(def.getBpmnProcessId())) done=true;
            else path.add(p.getElementId());
          }
          if(r.getValue() instanceof TimerRecordValue t && t.getProcessInstanceKey()==key && r.getIntent().name().equals("CREATED"))delay=Math.round((t.getDueDate()-r.getTimestamp())/1000.0);
        }
        System.out.println("PUBLIC "+java.nio.file.Path.of(file).getFileName()+" "+String.join(",",path)+" "+delay+" "+done);
      }
    } finally { engine.stop(); }
    System.exit(0); // embedded transport leaves background threads on some JDKs
  }
}
