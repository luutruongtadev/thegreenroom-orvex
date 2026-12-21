import org.camunda.bpm.engine.ProcessEngineConfiguration;
import org.camunda.bpm.engine.ProcessEngineException;
import java.nio.file.*;

class Deploy7 {
  public static void main(String[] files) throws Exception {
    var engine = ProcessEngineConfiguration.createStandaloneInMemProcessEngineConfiguration()
        .setJdbcUrl("jdbc:h2:mem:deploy;DB_CLOSE_DELAY=-1").setJobExecutorActivate(false)
        .setDatabaseSchemaUpdate("true").buildProcessEngine();
    try {
      var repo = engine.getRepositoryService();
      for (var file : files) {
        String result;
        try {
          var dep = repo.createDeployment().addString("model.bpmn", Files.readString(Path.of(file))).deploy();
          var n = repo.createProcessDefinitionQuery().deploymentId(dep.getId()).count();
          result = "ACCEPTED " + n;
        } catch (ProcessEngineException e) {
          if (!e.getMessage().contains("ENGINE-09005")) throw e;
          result = "REJECTED " + e.getMessage().replaceAll("\\s+", " ");
        }
        System.out.println("DEPLOY " + Path.of(file).getFileName() + " " + result);
      }
    } finally {
      engine.close();
    }
  }
}
