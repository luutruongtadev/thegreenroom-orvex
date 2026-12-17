import org.camunda.bpm.engine.ProcessEngineConfiguration;
import org.camunda.bpm.engine.impl.util.ClockUtil;
import java.util.*;
import java.nio.file.*;
class Compare7 {
  public static void main(String[] args) throws Exception {
    var engine = ProcessEngineConfiguration.createStandaloneInMemProcessEngineConfiguration()
        .setJdbcUrl("jdbc:h2:mem:verify;DB_CLOSE_DELAY=-1").setJobExecutorActivate(false)
        .setHistory("full").setDatabaseSchemaUpdate("true").buildProcessEngine();
    try {
      engine.getRepositoryService().createDeployment()
        .addString("order.bpmn", Files.readString(Path.of("order7.bpmn")))
        .addString("tier.dmn", Files.readString(Path.of("tier7.dmn"))).deploy();
      for(int amount:new int[]{99,100,101}){
        ClockUtil.setCurrentTime(new Date());
        var id=engine.getRuntimeService().startProcessInstanceByKey("ReviewOrder",Map.of("amount",amount)).getId();
        var jobs=engine.getManagementService();
        var job=jobs.createJobQuery().processInstanceId(id).singleResult();
        long delay=0;
        if(job!=null){
          delay=(job.getDuedate().getTime()-ClockUtil.getCurrentTime().getTime())/1000;
          ClockUtil.setCurrentTime(job.getDuedate());
          jobs.executeJob(job.getId());
        }
        var history=engine.getHistoryService();
        var path=history.createHistoricActivityInstanceQuery().processInstanceId(id).orderPartiallyByOccurrence().asc().list()
           .stream().map(a->a.getActivityId()).toList();
        var result=history.createHistoricVariableInstanceQuery().processInstanceId(id).variableName("tierResult").singleResult().getValue();
        var done=history.createHistoricProcessInstanceQuery().processInstanceId(id).finished().count()==1;
        System.out.println("TRACE "+amount+" "+String.join(",",path)+" \""+result+"\" "+delay+" "+done);
      }
      engine.getRepositoryService().createDeployment()
          .addString("multi7.bpmn", Files.readString(Path.of("multi7.bpmn"))).deploy();
      var review = engine.getRuntimeService().startProcessInstanceByKey("MultiReview",
          Map.of("reviewers", new ArrayList<>(List.of("Ana", "Bob", "Chi"))));
      var reviewers = new ArrayList<String>();
      for (int i = 0; i < 3; i++) {
        var task = engine.getTaskService().createTaskQuery().processInstanceId(review.getId()).singleResult();
        reviewers.add(task.getAssignee());
        engine.getTaskService().complete(task.getId());
      }
      var completed = engine.getHistoryService().createHistoricProcessInstanceQuery()
          .processInstanceId(review.getId()).finished().count() == 1;
      System.out.println("MULTI " + String.join(",", reviewers) + " " + completed);
      for (String file:args) {
        var repo=engine.getRepositoryService();
        var dep=repo.createDeployment().addString("public.bpmn",Files.readString(Path.of(file))).deploy();
        var def=repo.createProcessDefinitionQuery().deploymentId(dep.getId()).singleResult();
        var id=engine.getRuntimeService().startProcessInstanceById(def.getId()).getId();
        var tasks=engine.getTaskService();
        var assignees = new ArrayList<String>();
        for (int i = 0; i < 2; i++) {
          var task = tasks.createTaskQuery().processInstanceId(id).singleResult();
          if (task == null) break;
          assignees.add(Objects.toString(task.getAssignee(), "-"));
          tasks.complete(task.getId());
        }
        var history=engine.getHistoryService();
        var path=history.createHistoricActivityInstanceQuery().processInstanceId(id).orderPartiallyByOccurrence().asc().list()
           .stream().map(a->a.getActivityId()).toList();
        var done=history.createHistoricProcessInstanceQuery().processInstanceId(id).finished().count()==1;
        System.out.println("PUBLIC "+Path.of(file).getFileName()+" "+String.join(",",path)+" 0 "+done+" "+String.join(",",assignees));
      }
    } finally {ClockUtil.reset();engine.close();}
  }
}
